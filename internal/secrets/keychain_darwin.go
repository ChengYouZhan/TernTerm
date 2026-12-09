//go:build darwin

package secrets

import (
	"os"
	"os/exec"
)

// keychainAvailable reports whether the user has a default keychain file.
//
// Why: the keychain library shells out to /usr/bin/security, and writing an
// item when the user has no default keychain (a fresh account, a moved
// HOME, a sandboxed test run) makes macOS show a "A keychain cannot be
// found" dialog. `security default-keychain` only reads the setting and
// never shows UI, so it is asked first; without a keychain Ternterm uses
// the master-password vault silently instead.
func keychainAvailable() bool {
	out, err := exec.Command("/usr/bin/security", "default-keychain", "-d", "user").Output()
	if err != nil {
		return false
	}
	p := parseDefaultKeychain(string(out))
	if p == "" {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}
