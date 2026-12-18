package sshterm

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// defaultKeyNames are the files tried, in this order, when a profile leaves
// KeyPath empty (see authMethods). FindKeys lists them first too.
var defaultKeyNames = []string{"id_ed25519", "id_ecdsa", "id_rsa"}

// DefaultSSHDir returns ~/.ssh, or "" when the home folder is unknown.
func DefaultSSHDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".ssh")
}

// FindKeys lists the private keys in dir that the UI can offer as choices:
// the default names first (in the order a blank KeyPath tries them), then any
// other file that has a matching ".pub" next to it, which is how ssh-keygen
// leaves a key pair. Only file names are looked at, never the contents, so
// listing does not read any secret. A missing dir gives an empty list.
func FindKeys(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	files := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			files[e.Name()] = true
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, n := range defaultKeyNames {
		if files[n] {
			out = append(out, filepath.Join(dir, n))
			seen[n] = true
		}
	}
	var others []string
	for n := range files {
		if seen[n] || strings.HasSuffix(n, ".pub") || !files[n+".pub"] {
			continue
		}
		others = append(others, n)
	}
	sort.Strings(others)
	for _, n := range others {
		out = append(out, filepath.Join(dir, n))
	}
	return out
}
