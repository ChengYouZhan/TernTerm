package adb

import "testing"

func TestADBHostname(t *testing.T) {
	f := startFakeADB(t)
	f.sh.Hostname = "localhost"
	m, _ := newFilesModule(t, f)
	h, err := m.Hostname("dev1")
	if err != nil {
		t.Fatal(err)
	}
	if h != "localhost" {
		t.Errorf("Hostname = %q", h)
	}
}
