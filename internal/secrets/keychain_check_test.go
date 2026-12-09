package secrets

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseDefaultKeychain(t *testing.T) {
	cases := map[string]string{
		"    \"/Users/me/Library/Keychains/login.keychain-db\"\n": "/Users/me/Library/Keychains/login.keychain-db",
		"\"/Volumes/x/my keys.keychain\"":                         "/Volumes/x/my keys.keychain",
		"":                                                        "",
		"security: A default keychain could not be found.": "",
	}
	for in, want := range cases {
		if got := parseDefaultKeychain(in); got != want {
			t.Errorf("parseDefaultKeychain(%q) = %q, want %q", in, got, want)
		}
	}
}

// recordingStore fails the test if anything is written: on macOS a write to
// a missing keychain is what pops up the "keychain cannot be found" dialog.
type recordingStore struct{ sets int }

func (r *recordingStore) Get(string) (string, error) { return "", ErrNotFound }
func (r *recordingStore) Set(string, string) error   { r.sets++; return nil }
func (r *recordingStore) Delete(string) error        { return nil }

// Regression: with no default keychain (here: an empty HOME) the startup
// probe wrote to the keychain, and macOS showed a dialog. Now the vault is
// chosen without touching the keychain at all.
func TestNoKeychainPicksVaultWithoutProbing(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the missing-keychain dialog is macOS-only")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TERNTERM_SECRETS", "")
	kc := &recordingStore{}
	a := NewAuto(filepath.Join(t.TempDir(), "vault.json"), kc)
	if kc.sets != 0 {
		t.Fatalf("keychain was written %d time(s) although none exists", kc.sets)
	}
	if got := a.Status().Backend; got != "vault" {
		t.Fatalf("backend = %q, want vault", got)
	}
}
