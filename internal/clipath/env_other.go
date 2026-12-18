//go:build !windows

package clipath

import (
	"errors"
	"os"
	"path/filepath"
)

// defaultBinDir is ~/.local/bin, which most Linux distributions already put
// on PATH for login shells.
func defaultBinDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "ternterm-bin")
	}
	return filepath.Join(home, ".local", "bin")
}

// userPathEnv only reads PATH: on Linux and macOS PATH comes from shell
// start-up files, which Ternterm does not edit. Status.PathHint tells the
// user what to add when ~/.local/bin is missing.
type userPathEnv struct{}

func (userPathEnv) CanSet() bool         { return false }
func (userPathEnv) Get() (string, error) { return os.Getenv("PATH"), nil }
func (userPathEnv) Set(string) error {
	return errors.New("editing PATH is not supported on this platform")
}
