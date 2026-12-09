package version

import "testing"

func TestCurrent(t *testing.T) {
	info := Current()
	if info.Version == "" {
		t.Fatal("Version should not be empty")
	}
	if info.GoVersion == "" || info.OS == "" || info.Arch == "" {
		t.Fatalf("runtime fields should be populated: %+v", info)
	}
}
