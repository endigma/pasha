package sshagentcmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/caarlos0/env/v11"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setVariables sets the variables of the command and makes all others empty.
func setVariables(t *testing.T, vars map[string]string) {
	t.Helper()

	for _, v := range variables {
		t.Setenv(v.name, vars[v.name])
	}
}

func TestCommand(t *testing.T) {
	run := func(t *testing.T, args ...string) error {
		t.Helper()

		return New("dev").Run(t.Context(), append([]string{"ssh-agent"}, args...))
	}

	t.Run("fails for an argument", func(t *testing.T) {
		require.ErrorContains(t, run(t, "op://v/a/b"), "op://v/a/b")
	})

	t.Run("names each required variable that is empty", func(t *testing.T) {
		setVariables(t, nil)

		err := run(t)
		require.ErrorContains(t, err, "PASHA_SSH_AGENT_SOCK")
		require.ErrorContains(t, err, "PASHA_SSH_AGENT_KEYS")
	})

	t.Run("fails when the list of keys has only separators", func(t *testing.T) {
		setVariables(t, map[string]string{"PASHA_SSH_AGENT_SOCK": "/nonexistent/s", "PASHA_SSH_AGENT_KEYS": " , "})
		require.ErrorContains(t, run(t), "PASHA_SSH_AGENT_KEYS")
	})
}

func TestVariables(t *testing.T) {
	t.Run("list each variable that the config reads", func(t *testing.T) {
		params, err := env.GetFieldParams(&config{})
		require.NoError(t, err)

		read := make([]string, 0, len(params))
		for _, p := range params {
			read = append(read, p.Key)
		}

		listed := make([]string, 0, len(variables))
		for _, v := range variables {
			listed = append(listed, v.name)
		}

		assert.ElementsMatch(t, read, listed)
	})
}

func TestConfigReferences(t *testing.T) {
	t.Run("have no spaces around them and no empty items", func(t *testing.T) {
		refs, err := config{Keys: []string{"op://v/a/private key", " op://v/b/private key", ""}}.references()
		require.NoError(t, err)
		assert.Equal(t, []string{"op://v/a/private key", "op://v/b/private key"}, refs)
	})
}

func TestTokenStore(t *testing.T) {
	// Without systemd-creds on the PATH, the store uses a plain file.
	t.Setenv("PATH", t.TempDir())

	t.Run("returns the saved token from a file that only the user can read", func(t *testing.T) {
		store := tokenStore{filepath.Join(t.TempDir(), "pasha")}

		encrypted, err := store.save(t.Context(), "token")
		require.NoError(t, err)
		assert.False(t, encrypted)

		token, err := store.load(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "token", token)

		info, err := os.Stat(store.plain())
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	})

	t.Run("returns nothing when there is no token or after a removal", func(t *testing.T) {
		store := tokenStore{t.TempDir()}

		_, err := store.save(t.Context(), "token")
		require.NoError(t, err)
		require.NoError(t, store.remove())
		require.NoError(t, store.remove())

		token, err := store.load(t.Context())
		require.NoError(t, err)
		assert.Empty(t, token)
	})
}

func TestSystemdUnit(t *testing.T) {
	t.Run("quotes the characters that systemd and the template read", func(t *testing.T) {
		unit := serviceSpec{vars: map[string]string{"A": `b c"d\e%f{{g`}}.systemdUnit()
		assert.Contains(t, unit, `Environment="A=b c\"d\\e%%f\x7b\x7bg"`+"\n")
	})

	t.Run("loads the token as a credential when the token is encrypted", func(t *testing.T) {
		answers := setup{token: "secret", keys: []string{"op://v/a/private key", "op://v/b/private key"}, socket: "/run/s"}
		store := tokenStore{"/home/u/.config/pasha"}

		unit := answers.spec("/bin/pasha", store, true).systemdUnit()
		assert.Contains(t, unit, "LoadCredentialEncrypted=op-token:"+store.encrypted()+"\n")
		assert.Contains(t, unit, "Environment=OP_SERVICE_ACCOUNT_TOKEN_FILE=%d/op-token\n")
		assert.Contains(t, unit, `Environment="PASHA_SSH_AGENT_KEYS=op://v/a/private key,op://v/b/private key"`)

		unit = answers.spec("/bin/pasha", store, false).systemdUnit()
		assert.NotContains(t, unit, "LoadCredential")
		assert.Contains(t, unit, "OP_SERVICE_ACCOUNT_TOKEN_FILE="+store.plain())
		assert.NotContains(t, unit, "secret")
	})
}
