package sftpfs

import (
	"testing"

	"ternterm/internal/fakesh"
)

func TestHostname(t *testing.T) {
	fake := &fakesh.Shell{Local: local, Hostname: "build-box"}
	m, _, _ := setupExec(t, fake.Run)
	h, err := m.Hostname("s1")
	if err != nil {
		t.Fatal(err)
	}
	if h != "build-box" {
		t.Errorf("Hostname = %q", h)
	}
	if !fake.Ran(HostnameCmd) {
		t.Error("did not run the shared hostname command")
	}
}
