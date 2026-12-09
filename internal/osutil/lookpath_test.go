package osutil

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// GUI apps on macOS start with a minimal PATH; tools in the usual install
// folders (here: $HOME/.local/bin) must still be found.
func TestLookPathFallsBackToInstallDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fallback folders are Unix-only")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir()) // empty folder: nothing is on PATH

	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(bin, "ternterm-fake-tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A non-executable file of the same kind must be ignored.
	if err := os.WriteFile(filepath.Join(bin, "ternterm-not-exec"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := LookPath("ternterm-fake-tool")
	if err != nil {
		t.Fatalf("LookPath: %v", err)
	}
	if got != tool {
		t.Fatalf("LookPath = %q, want %q", got, tool)
	}

	if _, err := LookPath("ternterm-not-exec"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("non-executable file: err = %v, want exec.ErrNotFound", err)
	}
	// An explicit path is never replaced by a fallback folder's binary.
	if _, err := LookPath("./ternterm-fake-tool"); err == nil {
		t.Fatal("explicit relative path should not use fallback folders")
	}
}
