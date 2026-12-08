package xfer

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A hostile or broken server must not be able to write outside the target
// folder through "../" or absolute names in the tar stream.
func TestExtractTarStaysInside(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(h *tar.Header, body string) {
		h.Size = int64(len(body))
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		tw.WriteHeader(h)
		tw.Write([]byte(body))
	}
	add(&tar.Header{Name: "../evil.txt", Mode: 0o644}, "x")
	add(&tar.Header{Name: "ok/../../evil2.txt", Mode: 0o644}, "x")
	add(&tar.Header{Name: "/abs.txt", Mode: 0o644}, "inside")
	add(&tar.Header{Name: "ok/file.txt", Mode: 0o644}, "fine")
	add(&tar.Header{Name: "ok/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, "")
	add(&tar.Header{Name: "ok/hard", Typeflag: tar.TypeLink, Linkname: "ok/file.txt"}, "")
	tw.Close()

	parent := t.TempDir()
	dir := filepath.Join(parent, "x")
	os.Mkdir(dir, 0o755)
	skipped, err := ExtractTar(context.Background(), &buf, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"evil.txt", "evil2.txt"} {
		if _, err := os.Stat(filepath.Join(parent, n)); err == nil {
			t.Fatalf("%s escaped the target folder", n)
		}
	}
	// "/abs.txt" and "../evil.txt" are re-rooted inside dir, never outside.
	if b, _ := os.ReadFile(filepath.Join(dir, "abs.txt")); string(b) != "inside" {
		t.Fatalf("abs.txt = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "ok", "hard")); string(b) != "fine" {
		t.Fatalf("hard link copy = %q", b)
	}
	if len(skipped) != 1 || skipped[0] != "ok/link" {
		t.Fatalf("skipped = %v", skipped)
	}
}

func TestShQuote(t *testing.T) {
	if got := ShQuote("it's"); got != `'it'\''s'` {
		t.Fatal(got)
	}
}
