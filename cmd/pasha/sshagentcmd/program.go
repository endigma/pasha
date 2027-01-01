package sshagentcmd

import (
	"os"
	"path/filepath"
)

// stableProgram returns a path of the program that stays the same after an
// upgrade. Many package managers keep each version in its own folder, and the
// service must not name a folder that an upgrade deletes.
func stableProgram(exe string) (string, error) {
	exe, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}

	// mise has a link with the name "latest" next to the folders of the versions.
	for folder := filepath.Dir(exe); folder != filepath.Dir(folder); folder = filepath.Dir(folder) {
		latest := filepath.Join(filepath.Dir(folder), "latest")
		if latest != folder && isSameFile(latest, folder) {
			rest, err := filepath.Rel(folder, exe)

			return filepath.Join(latest, rest), err
		}
	}

	// Homebrew and Nix have a link to the program in a folder of the PATH.
	for _, folder := range filepath.SplitList(os.Getenv("PATH")) {
		link := filepath.Join(folder, filepath.Base(exe))
		if filepath.IsAbs(link) && isSameFile(link, exe) {
			return link, nil
		}
	}

	return exe, nil
}

func isSameFile(a, b string) bool {
	infoA, errA := os.Stat(a) //nolint:gosec // The user controls their own PATH.
	infoB, errB := os.Stat(b)

	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}
