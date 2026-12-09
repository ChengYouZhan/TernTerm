package osutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// LookPath finds an executable like exec.LookPath, but when name is a bare
// command (no folder in it) and is not on PATH, it also tries the folders
// where package managers usually install command-line tools.
//
// Why this exists: an app started from the macOS Dock or Finder (and from
// some Linux desktop launchers) does not read the user's shell profile, so
// its PATH is only /usr/bin:/bin:/usr/sbin:/sbin. A tool installed with
// Homebrew (/opt/homebrew/bin/cloudflared) works in the user's terminal but
// exec.LookPath cannot see it from inside the app.
//
// Windows GUI apps get the full user PATH from Explorer, so there the
// fallback is skipped and this behaves exactly like exec.LookPath.
func LookPath(name string) (string, error) {
	p, err := exec.LookPath(name)
	if err == nil {
		return p, nil
	}
	// A name with a folder in it ("./x", "/opt/x") is the user's explicit
	// choice: never swap it for a different binary of the same name.
	if runtime.GOOS == "windows" || strings.ContainsAny(name, `/\`) {
		return "", err
	}
	for _, dir := range fallbackBinDirs() {
		cand := filepath.Join(dir, name)
		if isExecutableFile(cand) {
			return cand, nil
		}
	}
	// Keep the original error so callers still get exec.ErrNotFound.
	return "", err
}

// fallbackBinDirs lists the usual install folders, most specific first.
func fallbackBinDirs() []string {
	dirs := []string{
		"/opt/homebrew/bin",              // Homebrew, Apple Silicon
		"/usr/local/bin",                 // Homebrew on Intel Macs, manual installs
		"/opt/local/bin",                 // MacPorts
		"/home/linuxbrew/.linuxbrew/bin", // Homebrew on Linux
		"/snap/bin",                      // Ubuntu snaps
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"), // pipx, manual installs
			filepath.Join(home, "bin"),
		)
	}
	return dirs
}

// isExecutableFile reports whether p is a regular file (symlinks followed)
// with at least one execute bit set.
func isExecutableFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}
