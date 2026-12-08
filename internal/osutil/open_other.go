//go:build !windows

package osutil

import (
	"os/exec"
	"runtime"
)

// OpenDefault opens a file with the desktop's default program.
// The path is passed as an argument, never through a shell.
func OpenDefault(path string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", path).Start()
	}
	return exec.Command("xdg-open", path).Start()
}
