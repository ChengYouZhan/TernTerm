// Package osutil holds small OS integrations.
package osutil

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// Reveal shows a file in the OS file manager (selected on Windows/macOS,
// its folder opened on Linux).
func Reveal(p string) error {
	switch runtime.GOOS {
	case "windows":
		// explorer returns exit code 1 even on success, so ignore Wait's error.
		return exec.Command("explorer", "/select,", filepath.Clean(p)).Start()
	case "darwin":
		return exec.Command("open", "-R", p).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(p)).Start()
	}
}

// OpenFolder opens a directory directly in the OS file manager. On Windows,
// launching explorer.exe avoids ShellExecute COM-initialization issues on
// background goroutines.
func OpenFolder(dir string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer", filepath.Clean(dir)).Start()
	case "darwin":
		return exec.Command("open", dir).Start()
	default:
		return exec.Command("xdg-open", dir).Start()
	}
}
