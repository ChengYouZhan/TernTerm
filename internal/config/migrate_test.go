package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenCopiesLegacyFolder(t *testing.T) {
	base := t.TempDir()
	old := filepath.Join(base, legacyAppDir)
	files := map[string]string{
		"config.json":                   `{"shell":"bash"}`,
		"known_hosts":                   "host ssh-ed25519 AAAA\n",
		"vault.json":                    "{}",
		"plugins/mine/plugin.json":      `{"id":"mine"}`,
		"plugin-data/llm-recorder.json": "{}",
	}
	for name, body := range files {
		p := filepath.Join(old, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	s, err := openIn(base)
	if err != nil {
		t.Fatal(err)
	}
	if s.Dir() != filepath.Join(base, appDir) {
		t.Fatalf("Dir = %s", s.Dir())
	}
	if got := s.Shell(); got != "bash" {
		t.Fatalf("settings not carried over: shell = %q", got)
	}
	for name, body := range files {
		b, err := os.ReadFile(filepath.Join(base, appDir, filepath.FromSlash(name)))
		if err != nil || string(b) != body {
			t.Fatalf("%s: %q, %v", name, b, err)
		}
		if _, err := os.Stat(filepath.Join(old, filepath.FromSlash(name))); err != nil {
			t.Fatalf("old %s should stay for older builds: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(base, appDir+".migrating")); !os.IsNotExist(err) {
		t.Fatalf("temporary folder left behind: %v", err)
	}

	// Once the new folder exists, the old one is never copied again.
	if err := os.WriteFile(filepath.Join(old, "config.json"), []byte(`{"shell":"zsh"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err = openIn(base)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Shell(); got != "bash" {
		t.Fatalf("second open overwrote the new settings: shell = %q", got)
	}
}

func TestOpenWithoutLegacyFolder(t *testing.T) {
	base := t.TempDir()
	s, err := openIn(base)
	if err != nil {
		t.Fatal(err)
	}
	if s.Dir() != filepath.Join(base, appDir) {
		t.Fatalf("Dir = %s", s.Dir())
	}
}
