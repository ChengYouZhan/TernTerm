package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// xorSealer stands in for the Android Keystore.
type xorSealer struct{ broken bool }

func (x *xorSealer) Seal(p []byte) ([]byte, error) {
	out := bytes.Clone(p)
	for i := range out {
		out[i] ^= 0x5a
	}
	return out, nil
}

func (x *xorSealer) Open(p []byte) ([]byte, error) {
	if x.broken {
		return nil, errors.New("key was lost")
	}
	return x.Seal(p)
}

func TestSealedStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.json")
	x := &xorSealer{}
	s := NewSealed(path, x)
	if _, err := s.Get("a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}
	if err := s.Set("a", "hunter2"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); bytes.Contains(b, []byte("hunter2")) {
		t.Error("the secret is in the file in plain text")
	}
	if v, err := NewSealed(path, x).Get("a"); err != nil || v != "hunter2" {
		t.Errorf("reopened: %q, %v", v, err)
	}
	x.broken = true
	if _, err := s.Get("a"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("lost key: %v", err)
	}
	if err := s.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}
