package sshagentcmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testGitConfig = "/c/gitconfig"

func testTarget(t *testing.T, name, content string) target {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")

	for _, target := range targets(t.TempDir(), testGitConfig) {
		if target.name == name {
			_, err := replaceFile(target.path, content)
			require.NoError(t, err)

			return target
		}
	}

	require.Fail(t, "no such target", name)

	return target{}
}

func TestTarget(t *testing.T) {
	for name, files := range map[string]struct{ before, after string }{
		"Claude Code": {
			"{\n  \"z\": 1,\n  \"env\": {\n    \"A\": \"b\"\n  }\n}\n",
			`{
  "z": 1,
  "env": {
    "A": "b",
    "SSH_AUTH_SOCK": "/new",
    "GIT_CONFIG_COUNT": "1",
    "GIT_CONFIG_KEY_0": "include.path",
    "GIT_CONFIG_VALUE_0": "/c/gitconfig"
  }
}
`,
		},
		"Codex": {
			"model = \"x\"\n[shell_environment_policy]\ninherit = \"all\"\n",
			`model = "x"
[shell_environment_policy]
inherit = "all"
# Added by pasha ssh-agent install
[shell_environment_policy.set]
SSH_AUTH_SOCK = "/new"
GIT_CONFIG_COUNT = "1"
GIT_CONFIG_KEY_0 = "include.path"
GIT_CONFIG_VALUE_0 = "/c/gitconfig"
`,
		},
	} {
		t.Run("replaces the old variables and restores the content for "+name, func(t *testing.T) {
			target := testTarget(t, name, files.before)
			content := files.before

			for _, socket := range []string{"/old", "/new"} {
				var err error

				content, err = target.unset(content)
				require.NoError(t, err)
				content, err = target.set(content, agentVariables(socket, testGitConfig))
				require.NoError(t, err)
			}

			assert.Equal(t, files.after, content)

			content, err := target.unset(content)
			require.NoError(t, err)
			assert.Equal(t, files.before, content)
		})
	}

	for name, test := range map[string]struct{ target, content string }{
		"when Claude Code has settings that are not JSON":  {"Claude Code", "{ // comment\n}"},
		"when Claude Code has one of the variables":        {"Claude Code", `{"env":{"SSH_AUTH_SOCK":"/mine"}}`},
		"when Codex has a table for the variables already": {"Codex", "[shell_environment_policy.set]\nA = \"b\"\n"},
	} {
		t.Run("is not set "+name, func(t *testing.T) {
			_, err := testTarget(t, test.target, test.content).set(test.content, agentVariables("/s", testGitConfig))
			require.Error(t, err)
		})
	}

	for name, more := range map[string]string{
		"when the user added a variable to our Codex table": "A = \"b\"\n",
		"when the user changed our Codex table":             "",
	} {
		t.Run("is not removed "+name, func(t *testing.T) {
			target := testTarget(t, "Codex", "")

			content, err := target.set("", agentVariables("/s", testGitConfig))
			require.NoError(t, err)

			if content += more; more == "" {
				content = codexMarker + "[other]\n"
			}

			_, err = target.unset(content)
			require.ErrorContains(t, err, "by hand")
		})
	}
}

func TestApplyTargets(t *testing.T) {
	t.Run("keeps the Git and jj settings only while a coding agent uses them", func(t *testing.T) {
		gitConfig := filepath.Join(t.TempDir(), "gitconfig")
		jjConfig := filepath.Join(t.TempDir(), "conf.d", "pasha.toml")
		claude := claudeTarget(t.TempDir(), gitConfig)
		ctx := zerolog.Nop().WithContext(t.Context())

		answers := setup{socket: "/s", targets: []string{claude.name}, signingKey: "ssh-ed25519 AAAA"}
		require.NoError(t, applyTargets(ctx, []target{claude}, gitConfig, jjConfig, answers))
		assert.True(t, claude.isSet())

		content, err := readFile(gitConfig)
		require.NoError(t, err)
		assert.Contains(t, content, "key::ssh-ed25519 AAAA")

		content, err = readFile(jjConfig)
		require.NoError(t, err)
		assert.Contains(t, content, `key = "ssh-ed25519 AAAA"`)

		require.NoError(t, applyTargets(ctx, []target{claude}, gitConfig, jjConfig, setup{}))
		assert.False(t, claude.isSet())
		assert.NoFileExists(t, gitConfig)
		assert.NoFileExists(t, jjConfig)
	})
}

func TestJJFile(t *testing.T) {
	t.Run("sorts after the files of the user", func(t *testing.T) {
		assert.Greater(t, filepath.Base(jjFile(t.TempDir())), "profile.toml")
	})
}

func TestReplaceJJ(t *testing.T) {
	t.Run("fails and keeps the file when it has other settings", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "pasha.toml")
		settings := jjSettings(setup{signingKey: "ssh-ed25519 AAAA"}, testGitConfig)
		require.NoError(t, replaceJJ(path, settings))

		_, err := replaceFile(path, settings+"[ui]\ncolor = \"never\"\n")
		require.NoError(t, err)
		require.ErrorContains(t, replaceJJ(path, ""), path)
		assert.FileExists(t, path)
	})
}

func TestGitSettings(t *testing.T) {
	t.Run("do not turn on signing", func(t *testing.T) {
		assert.NotContains(t, gitSettings(setup{socket: "/s", signingKey: "ssh-ed25519 AAAA"}), "gpgsign")
	})

	t.Run("do not change signing without a signing key", func(t *testing.T) {
		assert.NotContains(t, gitSettings(setup{socket: "/s"}), "sign")
	})
}

func TestReplaceFile(t *testing.T) {
	t.Run("keeps the mode and a symbolic link", func(t *testing.T) {
		file, link := filepath.Join(t.TempDir(), "file"), filepath.Join(t.TempDir(), "link")
		require.NoError(t, os.WriteFile(file, []byte("a"), 0o640)) //nolint:gosec // The test checks that the mode stays.
		require.NoError(t, os.Symlink(file, link))

		changed, err := replaceFile(link, "b")
		require.NoError(t, err)
		assert.True(t, changed)

		destination, err := os.Readlink(link)
		require.NoError(t, err)
		assert.Equal(t, file, destination)

		content, err := readFile(file)
		require.NoError(t, err)
		assert.Equal(t, "b", content)

		info, err := os.Stat(file)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o640), info.Mode().Perm())
	})
}
