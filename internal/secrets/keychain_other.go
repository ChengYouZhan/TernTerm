//go:build !darwin

package secrets

// keychainAvailable: only macOS can pop up a dialog while probing, so other
// systems rely on the write/read/delete probe alone.
func keychainAvailable() bool { return true }
