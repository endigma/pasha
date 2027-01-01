// Package sshagent serves SSH keys on a Unix socket. Clients can list the keys
// and sign with them, but cannot change them.
package sshagent

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/rs/zerolog"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

var errReadOnly = errors.New("the agent is read-only")

// readOnly lets clients list keys and sign, but not change the key set. The
// agent itself can replace all keys while clients are connected.
type readOnly struct {
	ring atomic.Pointer[agent.ExtendedAgent]
}

func (r *readOnly) replace(ring agent.ExtendedAgent) { r.ring.Store(&ring) }
func (r *readOnly) keys() agent.ExtendedAgent        { return *r.ring.Load() }

func (r *readOnly) List() ([]*agent.Key, error)    { return r.keys().List() }
func (r *readOnly) Signers() ([]ssh.Signer, error) { return r.keys().Signers() }

func (r *readOnly) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return r.keys().Sign(key, data)
}

func (r *readOnly) SignWithFlags(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	return r.keys().SignWithFlags(key, data, flags)
}

func (r *readOnly) Extension(name string, contents []byte) ([]byte, error) {
	return r.keys().Extension(name, contents)
}

func (*readOnly) Add(agent.AddedKey) error   { return errReadOnly }
func (*readOnly) Remove(ssh.PublicKey) error { return errReadOnly }
func (*readOnly) RemoveAll() error           { return errReadOnly }
func (*readOnly) Lock([]byte) error          { return errReadOnly }
func (*readOnly) Unlock([]byte) error        { return errReadOnly }

// Resolver gets the secret that a 1Password reference selects.
type Resolver interface {
	Resolve(ctx context.Context, ref string) (string, error)
}

// Load gets a private key for each reference and returns an agent that
// has all of them. The comment of a key is its reference.
func Load(ctx context.Context, secrets Resolver, refs []string) (agent.ExtendedAgent, error) {
	ring, ok := agent.NewKeyring().(agent.ExtendedAgent)
	if !ok {
		return nil, errors.New("the keyring does not support signature flags")
	}

	for _, ref := range refs {
		pem, err := secrets.Resolve(ctx, ref+"?ssh-format=openssh")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ref, err)
		}

		if err := addKey(ring, ref, []byte(pem)); err != nil {
			return nil, fmt.Errorf("%s: %w", ref, err)
		}
	}

	keys, err := ring.List()
	if err != nil {
		return nil, err
	}

	for _, key := range keys {
		zerolog.Ctx(ctx).Info().
			Str("ref", key.Comment).
			Str("fingerprint", ssh.FingerprintSHA256(key)).
			Msg("loaded key")
	}

	return ring, nil
}

func addKey(ring agent.Agent, comment string, pem []byte) error {
	key, err := ssh.ParseRawPrivateKey(pem)
	if err != nil {
		return err
	}

	return ring.Add(agent.AddedKey{PrivateKey: key, Comment: comment})
}
