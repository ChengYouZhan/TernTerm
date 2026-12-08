package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVaultLifecycle(t *testing.T) {
	p := filepath.Join(t.TempDir(), "vault.json")
	v := NewVault(p)
	if v.Exists() || !v.Locked() {
		t.Fatal("new vault should be absent and locked")
	}
	if _, err := v.Get("a"); !errors.Is(err, ErrLocked) {
		t.Fatalf("Get on locked vault: %v", err)
	}
	if err := v.Set("a", "x"); !errors.Is(err, ErrLocked) {
		t.Fatalf("Set on locked vault: %v", err)
	}

	// First unlock creates it.
	if err := v.Unlock("master"); err != nil {
		t.Fatal(err)
	}
	testStore(t, v)
	if err := v.Set("ssh:1", "s3cret-密碼"); err != nil {
		t.Fatal(err)
	}

	// The file must not contain the secret in the clear.
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "s3cret") {
		t.Fatal("secret stored in plaintext")
	}

	// A fresh process: wrong password refused, right one works.
	v2 := NewVault(p)
	if err := v2.Unlock("nope"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	if err := v2.Unlock("master"); err != nil {
		t.Fatal(err)
	}
	if s, err := v2.Get("ssh:1"); err != nil || s != "s3cret-密碼" {
		t.Fatalf("Get = %q, %v", s, err)
	}

	v2.Lock()
	if _, err := v2.Get("ssh:1"); !errors.Is(err, ErrLocked) {
		t.Fatal("Lock did not lock")
	}
}

func TestVaultDetectsTampering(t *testing.T) {
	p := filepath.Join(t.TempDir(), "vault.json")
	v := NewVault(p)
	v.Unlock("master")
	v.Set("k", "v")
	b, _ := os.ReadFile(p)
	// Flip one character inside the base64 ciphertext.
	i := strings.Index(string(b), `"data": "`) + 20
	b[i] ^= 1
	os.WriteFile(p, b, 0o600)
	if err := NewVault(p).Unlock("master"); err == nil {
		t.Fatal("tampered vault opened")
	}
}

type brokenKeychain struct{}

func (brokenKeychain) Get(string) (string, error) { return "", errors.New("no dbus") }
func (brokenKeychain) Set(string, string) error   { return errors.New("no dbus") }
func (brokenKeychain) Delete(string) error        { return errors.New("no dbus") }

func TestAutoFallsBackToVault(t *testing.T) {
	a := NewAuto(filepath.Join(t.TempDir(), "vault.json"), brokenKeychain{})
	st := a.Status()
	if st.Backend != "vault" || !st.Locked || st.Initialized {
		t.Fatalf("status = %+v", st)
	}
	if err := a.Unlock("m"); err != nil {
		t.Fatal(err)
	}
	if err := a.Set("k", "v"); err != nil {
		t.Fatal(err)
	}
	if st := a.Status(); st.Locked || !st.Initialized {
		t.Fatalf("after unlock status = %+v", st)
	}

	b := NewAuto(filepath.Join(t.TempDir(), "vault.json"), &Memory{})
	if b.Status().Backend != "keychain" {
		t.Fatal("working keychain should be preferred")
	}
}
