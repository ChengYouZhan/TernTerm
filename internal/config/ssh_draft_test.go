package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSSHDraftPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s, err := OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.SSHDraft(); ok {
		t.Fatal("expected no draft initially")
	}
	if err := s.ClearSSHDraft(); err != nil { // no-op without a draft
		t.Fatal(err)
	}

	in := SSHProfile{
		ID: "ssh-123", HasPassword: true, // must not survive: a draft is not a profile
		Name: "dennispi-cloudflare", Host: "ssh.example.com", Port: 2222, User: "pi",
		Auth: "password", ProxyCommand: "cloudflared access ssh --hostname %h",
		Forwards: []ForwardRule{{ID: "f1", Kind: "local", BindPort: 8080, TargetHost: "127.0.0.1", TargetPort: 80}},
	}
	if err := s.SetSSHDraft(in); err != nil {
		t.Fatal(err)
	}

	// Survives an app restart.
	s2, err := OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s2.SSHDraft()
	if !ok {
		t.Fatal("draft lost after reload")
	}
	want := in
	want.ID, want.HasPassword = "", false
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SSHDraft = %+v, want %+v", got, want)
	}
	if len(s2.SSHProfiles()) != 0 {
		t.Fatal("a draft must not show up as a saved profile")
	}

	if err := s2.ClearSSHDraft(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sshDraft") {
		t.Fatalf("config.json still has the draft after clear:\n%s", b)
	}
}
