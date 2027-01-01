package sshagent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const testRef = "op://worker/deploy-key/private key"

// secrets is a Resolver with fixed values.
type secrets map[string]string

func (s secrets) Resolve(_ context.Context, ref string) (string, error) {
	value, ok := s[ref]
	if !ok {
		return "", errors.New("no such secret")
	}

	return value, nil
}

func newSecrets(t *testing.T) (secrets, ssh.PublicKey) {
	t.Helper()

	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	block, err := ssh.MarshalPrivateKey(private, "")
	require.NoError(t, err)

	key, err := ssh.NewPublicKey(public)
	require.NoError(t, err)

	return secrets{testRef + "?ssh-format=openssh": string(pem.EncodeToMemory(block))}, key
}

// start serves a new key and returns a connected client and the public key.
func start(t *testing.T, socket string) (agent.ExtendedAgent, ssh.PublicKey) {
	t.Helper()

	values, key := newSecrets(t)

	return startWith(t, socket, loader(values), nil), key
}

func loader(values secrets) Loader {
	return func(ctx context.Context) (agent.ExtendedAgent, error) {
		return Load(ctx, values, []string{testRef})
	}
}

// noKeys is a loader for an agent that must not start.
func noKeys(context.Context) (agent.ExtendedAgent, error) {
	return agent.NewKeyring().(agent.ExtendedAgent), nil
}

func startWith(t *testing.T, socket string, load Loader, reload <-chan os.Signal) agent.ExtendedAgent {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- ListenAndServe(ctx, socket, load, reload) }()

	t.Cleanup(func() {
		cancel()

		// The client is connected here, so this also checks that an open
		// connection does not prevent the stop.
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("the agent did not stop")
		}

		assert.NoFileExists(t, socket)
	})

	var conn net.Conn

	require.Eventually(t, func() bool {
		var (
			d   net.Dialer
			err error
		)

		conn, err = d.DialContext(t.Context(), "unix", socket)

		return err == nil
	}, 5*time.Second, 5*time.Millisecond)

	return agent.NewClient(conn)
}

func TestLoad(t *testing.T) {
	t.Run("returns all keys when there is more than one reference", func(t *testing.T) {
		const secondRef = "op://worker/backup-key/private key"

		values, first := newSecrets(t)
		others, second := newSecrets(t)
		values[secondRef+"?ssh-format=openssh"] = others[testRef+"?ssh-format=openssh"]

		ring, err := Load(t.Context(), values, []string{testRef, secondRef})
		require.NoError(t, err)

		keys, err := ring.List()
		require.NoError(t, err)
		require.Len(t, keys, 2)
		assert.Equal(t, testRef, keys[0].Comment)
		assert.Equal(t, secondRef, keys[1].Comment)

		for _, key := range []ssh.PublicKey{first, second} {
			signature, err := ring.Sign(key, []byte("data"))
			require.NoError(t, err)
			require.NoError(t, key.Verify([]byte("data"), signature))
		}
	})

	t.Run("names the reference when the secret does not resolve", func(t *testing.T) {
		_, err := Load(t.Context(), secrets{}, []string{testRef})
		require.ErrorContains(t, err, testRef)
	})

	t.Run("names the reference when the secret is not a private key", func(t *testing.T) {
		values := secrets{testRef + "?ssh-format=openssh": "not a key"}

		_, err := Load(t.Context(), values, []string{testRef})
		require.ErrorContains(t, err, testRef)
	})
}

func TestListenAndServe(t *testing.T) {
	t.Run("lists the keys with their references as comments", func(t *testing.T) {
		client, key := start(t, filepath.Join(t.TempDir(), "s"))

		keys, err := client.List()
		require.NoError(t, err)
		require.Len(t, keys, 1)
		assert.Equal(t, testRef, keys[0].Comment)
		assert.Equal(t, key.Marshal(), keys[0].Blob)
	})

	t.Run("signs data with a loaded key", func(t *testing.T) {
		client, key := start(t, filepath.Join(t.TempDir(), "s"))

		signature, err := client.Sign(key, []byte("data"))
		require.NoError(t, err)
		require.NoError(t, key.Verify([]byte("data"), signature))
	})

	t.Run("refuses changes to the keys", func(t *testing.T) {
		client, key := start(t, filepath.Join(t.TempDir(), "s"))

		_, private, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)

		require.Error(t, client.Add(agent.AddedKey{PrivateKey: private}))
		require.Error(t, client.Remove(key))
		require.Error(t, client.RemoveAll())
		require.Error(t, client.Lock([]byte("x")))
		require.Error(t, client.Unlock([]byte("x")))

		keys, err := client.List()
		require.NoError(t, err)
		assert.Len(t, keys, 1)
	})

	t.Run("makes a socket that only the current user can open", func(t *testing.T) {
		socket := filepath.Join(t.TempDir(), "s")
		start(t, socket)

		info, err := os.Stat(socket)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	})

	t.Run("replaces a socket that no process listens on", func(t *testing.T) {
		socket := filepath.Join(t.TempDir(), "s")

		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
		require.NoError(t, err)
		ln.SetUnlinkOnClose(false)
		require.NoError(t, ln.Close())
		require.FileExists(t, socket)

		client, _ := start(t, socket)

		_, err = client.List()
		require.NoError(t, err)
	})

	t.Run("fails and keeps the first agent when the socket is in use", func(t *testing.T) {
		socket := filepath.Join(t.TempDir(), "s")
		client, _ := start(t, socket)

		require.Error(t, ListenAndServe(t.Context(), socket, noKeys, nil))

		keys, err := client.List()
		require.NoError(t, err)
		assert.Len(t, keys, 1)
		assert.FileExists(t, socket)
	})

	t.Run("fails and keeps the file when the path is not a socket", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "s")
		require.NoError(t, os.WriteFile(path, []byte("data"), 0o600))

		require.Error(t, ListenAndServe(t.Context(), path, noKeys, nil))
		assert.FileExists(t, path)
	})
}

func TestReload(t *testing.T) {
	first, firstKey := newSecrets(t)
	second, secondKey := newSecrets(t)

	// The loader gives the first key, then an error, then the second key.
	results := make(chan secrets, 3)
	results <- first

	results <- secrets{}

	results <- second

	loads := make(chan struct{}, 3)
	load := func(ctx context.Context) (agent.ExtendedAgent, error) {
		defer func() { loads <- struct{}{} }()

		return loader(<-results)(ctx)
	}

	reload := make(chan os.Signal, 1)
	client := startWith(t, filepath.Join(t.TempDir(), "s"), load, reload)

	<-loads

	t.Run("keeps the keys when the load fails", func(t *testing.T) {
		reload <- syscall.SIGUSR1

		<-loads

		_, err := client.Sign(firstKey, []byte("data"))
		require.NoError(t, err)
	})

	t.Run("replaces the keys for a connected client when the load succeeds", func(t *testing.T) {
		reload <- syscall.SIGUSR1

		<-loads

		require.Eventually(t, func() bool {
			_, err := client.Sign(secondKey, []byte("data"))

			return err == nil
		}, 5*time.Second, 5*time.Millisecond)

		_, err := client.Sign(firstKey, []byte("data"))
		require.Error(t, err)
	})
}
