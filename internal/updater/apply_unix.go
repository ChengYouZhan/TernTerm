//go:build !windows

package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// replaceAndRelaunch atomically replaces the executable on POSIX systems and
// launches the updated binary.
func replaceAndRelaunch(newBin string) error {
	curExe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(curExe); err == nil {
		curExe = resolved
	}

	staged := curExe + ".new"
	if err := copyFile(newBin, staged, 0o755); err != nil {
		return fmt.Errorf("stage new executable: %w", err)
	}
	if err := os.Rename(staged, curExe); err != nil {
		_ = os.Remove(staged)
		return fmt.Errorf("replace executable: %w", err)
	}

	cmd := exec.Command(curExe)
	cmd.Dir = filepath.Dir(curExe)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("relaunch updated app: %w", err)
	}
	return nil
}
