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

type noopEmitter struct{}

func (noopEmitter) Emit(string, ...any) {}

func TestFinishTarDownloadSyncsTotalAndOverwrites(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "old.txt"), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}

	staging := filepath.Join(dir, ".staging")
	if err := os.MkdirAll(filepath.Join(staging, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "pkg", "new.txt"), []byte("fresh"), 0o600); err != nil {
		t.Fatal(err)
	}

	q := NewQueue("t", noopEmitter{}, 1)
	id := q.Start(context.Background(), Transfer{Direction: Download, Name: "pkg", Engine: "tar+ssh"}, func(ctx context.Context, p *Progress) error {
		// Simulate du overestimate (3837952) vs actual tar stream bytes (3778560).
		p.SetTotal(3837952)
		_ = p.Add(3778560)
		return FinishTarDownload(p, staging, "pkg", dst, nil)
	})
	tr, err := q.Wait(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if tr.State != "done" || tr.Bytes != tr.Total || tr.Bytes != 3778560 {
		t.Fatalf("expected state=done with synced bytes==total==3778560, got state=%s %d/%d", tr.State, tr.Bytes, tr.Total)
	}
	if _, err := os.Stat(filepath.Join(dst, "old.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected old.txt removed on overwrite")
	}
	if b, err := os.ReadFile(filepath.Join(dst, "new.txt")); err != nil || string(b) != "fresh" {
		t.Fatalf("expected new.txt='fresh', got %q err=%v", b, err)
	}
}
