//go:build !windows

package updater

import (
	"os/exec"
	"path/filepath"
)

// relaunch starts the updated executable; the caller then quits.
func relaunch(exe string) error {
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	return cmd.Start()
}
