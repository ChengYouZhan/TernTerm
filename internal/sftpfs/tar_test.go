package sftpfs

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"testing"

	"freextern/internal/fakesh"
)

// local maps a server path ("/C:/x" on Windows) to the local file system.
func local(p string) string {
	if runtime.GOOS == "windows" && len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func TestFolderTransfersUseTar(t *testing.T) {
	fake := &fakesh.Shell{Local: local}
	m, d, root := setupExec(t, fake.Run)
	home, err := m.Home("s1")
	if err != nil {
		t.Fatal(err)
	}

	// A folder with many small files, a nested dir and a name that needs quoting.
	src := filepath.Join(t.TempDir(), "proj")
	for i := 0; i < 50; i++ {
		p := filepath.Join(src, "src", fmt.Sprintf("f%02d.c", i))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(fmt.Sprintf("file %d", i)), 0o644)
	}
	os.WriteFile(filepath.Join(src, "it's here.txt"), []byte("quote"), 0o644)

	m.Upload("s1", []string{src}, home)
	if tr := wait(t, d); tr.State != "done" || tr.Engine != engineTar {
		t.Fatalf("upload = %+v", tr)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "proj", "it's here.txt")); string(b) != "quote" {
		t.Fatalf("uploaded file = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "proj", "src", "f49.c")); string(b) != "file 49" {
		t.Fatalf("uploaded nested file = %q", b)
	}

	out := t.TempDir()
	m.Download("s1", []string{path.Join(home, "proj")}, out)
	tr := wait(t, d)
	if tr.State != "done" || tr.Engine != engineTar || tr.Total == 0 {
		t.Fatalf("download = %+v", tr)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "proj", "src", "f07.c")); string(b) != "file 7" {
		t.Fatalf("downloaded file = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "proj", "it's here.txt")); string(b) != "quote" {
		t.Fatalf("downloaded quoted file = %q", b)
	}
	left, _ := os.ReadDir(out)
	if len(left) != 1 {
		t.Fatalf("staging folder left behind: %v", left)
	}

	if err := m.Remove("s1", path.Join(home, "proj")); err != nil {
		t.Fatal(err)
	}
	if !fake.Ran("rm -rf ") {
		t.Fatal("folder delete did not use rm -rf")
	}
	if _, err := os.Stat(filepath.Join(root, "proj")); err == nil {
		t.Fatal("folder still exists")
	}
}

func TestFolderTransfersFallBackToSFTP(t *testing.T) {
	m, d, root := setup(t) // server without exec: no tar
	home, _ := m.Home("s1")
	os.MkdirAll(filepath.Join(root, "dir"), 0o755)
	os.WriteFile(filepath.Join(root, "dir", "a"), []byte("x"), 0o644)
	m.Download("s1", []string{path.Join(home, "dir")}, t.TempDir())
	if tr := wait(t, d); tr.State != "done" || tr.Engine != engineSFTP {
		t.Fatalf("download = %+v", tr)
	}
}
