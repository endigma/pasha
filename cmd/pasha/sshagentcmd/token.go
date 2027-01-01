package sshagentcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// credentialName is the name of the systemd credential that has the token.
const credentialName = "op-token"

// tokenStore keeps the token and the socket path of the service on the disk.
type tokenStore struct{ folder string }

func newTokenStore() (tokenStore, error) {
	config, err := os.UserConfigDir()

	return tokenStore{filepath.Join(config, "pasha")}, err
}

// encrypted is a file that only systemd can read.
func (s tokenStore) encrypted() string { return filepath.Join(s.folder, "ssh-agent-token.cred") }

// plain is the file for a system without systemd credentials.
func (s tokenStore) plain() string { return filepath.Join(s.folder, "ssh-agent-token") }

// load returns the saved token, or an empty string when there is none.
func (s tokenStore) load(ctx context.Context) (string, error) {
	if _, err := os.Stat(s.encrypted()); err == nil {
		token, err := systemdCreds(ctx, nil, "decrypt", s.encrypted(), "-")

		return string(token), err
	}

	token, err := os.ReadFile(s.plain())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}

	return string(token), err
}

// save encrypts the token with systemd when that is possible. Otherwise it
// writes a file that only the user can read.
func (s tokenStore) save(ctx context.Context, token string) (encrypted bool, err error) {
	if err := os.MkdirAll(s.folder, 0o700); err != nil {
		return false, err
	}

	path, content := s.plain(), []byte(token)

	// This fails on macOS, and with a systemd that is older than version 256.
	if sealed, err := systemdCreds(ctx, content, "encrypt", "-", "-"); err == nil {
		path, content, encrypted = s.encrypted(), sealed, true
	}

	if err := s.remove(); err != nil {
		return false, err
	}

	return encrypted, os.WriteFile(path, content, 0o600)
}

// socketFile has the socket path, which a later run offers again.
func (s tokenStore) socketFile() string { return filepath.Join(s.folder, "ssh-agent-socket") }

// loadSocket returns the saved socket path, or an empty string.
func (s tokenStore) loadSocket() (string, error) {
	socket, err := os.ReadFile(s.socketFile())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}

	return string(socket), err
}

func (s tokenStore) saveSocket(socket string) error {
	return os.WriteFile(s.socketFile(), []byte(socket), 0o600)
}

// gitConfig has the Git settings for coding agents.
func (s tokenStore) gitConfig() string { return filepath.Join(s.folder, "gitconfig") }

func (s tokenStore) remove() error {
	for _, path := range []string{s.encrypted(), s.plain(), s.socketFile()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}

	return nil
}

func systemdCreds(ctx context.Context, stdin []byte, action string, files ...string) ([]byte, error) {
	args := append([]string{action, "--user", "--name=" + credentialName}, files...)
	cmd := exec.CommandContext(ctx, "systemd-creds", args...)
	cmd.Stdin = bytes.NewReader(stdin)

	out, err := cmd.Output()

	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return nil, fmt.Errorf("systemd-creds %s: %w: %s", action, err, strings.TrimSpace(string(exit.Stderr)))
	}

	return out, err
}
