package sftpfs

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"freextern/internal/xfer"
)

// fakePOSIX answers the few commands sftpfs sends over "exec" (tool probe,
// du, tar -c, tar -x, rm -rf), the way a Linux server would. It records each
// command so tests can check which path was taken.
type fakePOSIX struct {
	mu   sync.Mutex
	cmds []string
}

func (f *fakePOSIX) ran(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.cmds {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

// local maps a server path ("/C:/x" on Windows) to the local file system.
func local(p string) string {
	if runtime.GOOS == "windows" && len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func (f *fakePOSIX) exec(cmd string, stdin io.Reader, stdout, stderr io.Writer) int {
	f.mu.Lock()
	f.cmds = append(f.cmds, cmd)
	f.mu.Unlock()
	if strings.Contains(cmd, "command -v") {
		fmt.Fprint(stdout, "has:tar\nhas:rm\nhas:du\n")
		return 0
	}
	a := shSplit(cmd)
	switch {
	case len(a) == 3 && a[0] == "du" && a[1] == "-sk":
		fmt.Fprintf(stdout, "%d\t%s\n", (xfer.LocalSize(local(a[2]))+1023)/1024, a[2])
		return 0
	case len(a) == 3 && a[0] == "rm" && a[1] == "-rf":
		os.RemoveAll(local(a[2]))
		return 0
	case len(a) == 6 && a[0] == "tar" && a[3] == "-cf" && a[4] == "-":
		if err := tarCreate(stdout, local(a[2]), a[5]); err != nil {
			fmt.Fprintln(stderr, "tar:", err)
			return 2
		}
		return 0
	case len(a) == 5 && a[0] == "tar" && a[3] == "-xf" && a[4] == "-":
		if _, err := xfer.ExtractTar(context.Background(), stdin, local(a[2])); err != nil {
			fmt.Fprintln(stderr, "tar:", err)
			return 2
		}
		return 0
	}
	fmt.Fprintln(stderr, "sh: unknown command:", cmd)
	return 127
}

func tarCreate(w io.Writer, dir, name string) error {
	tw := tar.NewWriter(w)
	root := filepath.Join(dir, filepath.FromSlash(name))
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		fi, _ := d.Info()
		h, _ := tar.FileInfoHeader(fi, "")
		h.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			h.Name += "/"
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if d.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			tw.Write(b)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

// shSplit splits a command the way sh does for the quoting ShQuote produces.
func shSplit(s string) []string {
	var out []string
	var cur strings.Builder
	in, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case in && c == '\'':
			in = false
		case in:
			cur.WriteByte(c)
		case c == '\'':
			in, quoted = true, true
		case c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
		case c == ' ':
			if cur.Len() > 0 || quoted {
				out = append(out, cur.String())
			}
			cur.Reset()
			quoted = false
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 || quoted {
		out = append(out, cur.String())
	}
	return out
}

func TestFolderTransfersUseTar(t *testing.T) {
	fake := &fakePOSIX{}
	m, d, root := setupExec(t, fake.exec)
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
	if !fake.ran("rm -rf ") {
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
