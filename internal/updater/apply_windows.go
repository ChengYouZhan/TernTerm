//go:build windows

package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// replaceAndRelaunch swaps the running Windows executable by renaming it aside
// (Windows permits renaming a running .exe, just not overwriting it in place),
// copying the new binary into place, and starting the new process detached.
func replaceAndRelaunch(newBin string) error {
	curExe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(curExe); err == nil {
		curExe = resolved
	}

	oldExe := curExe + ".old"
	_ = os.Remove(oldExe)

	if err := os.Rename(curExe, oldExe); err != nil {
		return fmt.Errorf("backup current executable: %w", err)
	}
	if err := copyFile(newBin, curExe, 0o755); err != nil {
		_ = os.Rename(oldExe, curExe)
		return fmt.Errorf("install new executable: %w", err)
	}

	cmd := exec.Command(curExe)
	cmd.Dir = filepath.Dir(curExe)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("relaunch updated app: %w", err)
	}
	return nil
}
