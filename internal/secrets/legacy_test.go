package secrets

import (
	"errors"
	"testing"

	keyring "github.com/zalando/go-keyring"
)

// Passwords saved by FreeXtern (the app's old name) must still be found
// after the rename, and deleting one must remove it under both names.
func TestKeychainReadsPreRenameSecrets(t *testing.T) {
	keyring.MockInit() // in-memory keyring for this test process
	if err := keyring.Set(legacyService, "ssh:abc", "hunter2"); err != nil {
		t.Fatal(err)
	}
	k := Keychain{}
	v, err := k.Get("ssh:abc")
	if err != nil || v != "hunter2" {
		t.Fatalf("Get = %q, %v", v, err)
	}
	if v, err := keyring.Get(service, "ssh:abc"); err != nil || v != "hunter2" {
		t.Fatalf("not copied to the new service: %q, %v", v, err)
	}

	if err := k.Delete("ssh:abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Get("ssh:abc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after Delete, Get err = %v", err)
	}
	if _, err := keyring.Get(legacyService, "ssh:abc"); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("legacy entry survived Delete: %v", err)
	}
	if _, err := k.Get("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}
}
