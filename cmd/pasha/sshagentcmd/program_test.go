package sshagentcmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStableProgram(t *testing.T) {
	// The temporary folder of macOS is behind a symbolic link.
	newProgram := func(t *testing.T, path string) (root, exe string) {
		t.Helper()

		root, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)

		exe = filepath.Join(root, path)
		_, err = replaceFile(exe, "program")
		require.NoError(t, err)

		return root, exe
	}

	t.Run("returns the latest link when the folder of the version has one", func(t *testing.T) {
		root, exe := newProgram(t, "pasha/0.1.0/bin/pasha")
		require.NoError(t, os.Symlink("./0.1.0", filepath.Join(root, "pasha", "latest")))
		t.Setenv("PATH", filepath.Dir(exe))

		path, err := stableProgram(exe)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(root, "pasha", "latest", "bin", "pasha"), path)
	})

	t.Run("does not return the latest link when it has a different version", func(t *testing.T) {
		root, exe := newProgram(t, "pasha/0.1.0/pasha")
		require.NoError(t, os.Mkdir(filepath.Join(root, "pasha", "0.2.0"), 0o700))
		require.NoError(t, os.Symlink("./0.2.0", filepath.Join(root, "pasha", "latest")))
		t.Setenv("PATH", "")

		path, err := stableProgram(exe)
		require.NoError(t, err)
		assert.Equal(t, exe, path)
	})

	t.Run("returns the link in the PATH when there is one", func(t *testing.T) {
		root, exe := newProgram(t, "Cellar/pasha/0.1.0/bin/pasha")
		link := filepath.Join(root, "bin", "pasha")
		require.NoError(t, os.Mkdir(filepath.Dir(link), 0o700))
		require.NoError(t, os.Symlink(exe, link))
		t.Setenv("PATH", "relative:"+filepath.Dir(link))

		path, err := stableProgram(link)
		require.NoError(t, err)
		assert.Equal(t, link, path)
	})

	t.Run("returns the program when it has no link", func(t *testing.T) {
		_, exe := newProgram(t, "bin/pasha")
		t.Setenv("PATH", filepath.Dir(exe))

		path, err := stableProgram(exe)
		require.NoError(t, err)
		assert.Equal(t, exe, path)
	})
}
