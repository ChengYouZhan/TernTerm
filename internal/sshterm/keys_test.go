package sshterm

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFindKeys(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{
		"id_rsa", "id_rsa.pub", // default, listed after id_ed25519
		"id_ed25519",           // default without .pub: still listed
		"work_key", "work_key.pub",
		"aaa", "aaa.pub",
		"known_hosts", "config", // no .pub: not keys
		"orphan.pub", // public half only
	} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	got := FindKeys(dir)
	var want []string
	for _, n := range []string{"id_ed25519", "id_rsa", "aaa", "work_key"} {
		want = append(want, filepath.Join(dir, n))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FindKeys = %v, want %v", got, want)
	}
}

func TestFindKeysMissingDir(t *testing.T) {
	if got := FindKeys(filepath.Join(t.TempDir(), "nope")); len(got) != 0 {
		t.Fatalf("got %v, want none", got)
	}
}
