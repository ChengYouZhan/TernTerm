package localshell

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"ternterm/internal/config"
	"ternterm/internal/terminal"
	"ternterm/internal/textfile"
	"ternterm/internal/xfer"
)

type noopEmit struct{}

func (noopEmit) Emit(string, ...any) {}

func newTestModule(t *testing.T) *Module {
	t.Helper()
	store, err := config.OpenPath(filepath.Join(t.TempDir(), "c.json"))
	if err != nil {
		t.Fatal(err)
	}
	terms := terminal.NewManager(noopEmit{})
	m := New(terms, store, noopEmit{})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop() })
	return m
}

func TestFilesDisabledRefused(t *testing.T) {
	store, err := config.OpenPath(filepath.Join(t.TempDir(), "c.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := New(terminal.NewManager(noopEmit{}), store, noopEmit{})
	if _, err := m.Home(); err == nil {
		t.Fatal("expected Home to fail when module is disabled")
	}
	if _, err := m.List(t.TempDir()); err == nil {
		t.Fatal("expected List to fail when module is disabled")
	}
}

func TestListMkdirRenameRemove(t *testing.T) {
	m := newTestModule(t)
	root := t.TempDir()

	// Create files and folders.
	sub := filepath.Join(root, "b-dir")
	if err := m.Mkdir(sub); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	ents, err := m.List(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 2 {
		t.Fatalf("got %d entries, want 2", len(ents))
	}
	// Directories sort before files.
	if !ents[0].IsDir || ents[0].Name != "b-dir" {
		t.Fatalf("first entry = %+v, want dir b-dir", ents[0])
	}
	if ents[1].IsDir || ents[1].Name != "a.txt" || ents[1].Size != 5 {
		t.Fatalf("second entry = %+v, want file a.txt (5B)", ents[1])
	}

	// Rename
	renamed := filepath.Join(root, "c.txt")
	if err := m.Rename(filepath.Join(root, "a.txt"), renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(renamed); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}

	// Remove
	if err := m.Remove(renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(renamed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected file to be removed, err=%v", err)
	}

	// Refuse root deletion
	rootPath := "/"
	if runtime.GOOS == "windows" {
		rootPath = `C:\`
	}
	if err := m.Remove(rootPath); err == nil {
		t.Fatalf("expected Remove(%q) to be refused", rootPath)
	}
	if err := m.Remove(""); err == nil {
		t.Fatal("expected Remove(\"\") to be refused")
	}
}

func TestListWindowsDrives(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	m := newTestModule(t)
	ents, err := m.List("")
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) == 0 {
		t.Fatal("expected at least one drive on Windows")
	}
	for _, e := range ents {
		if !e.IsDir || len(e.Path) < 3 || e.Path[1:] != `:\` {
			t.Fatalf("unexpected drive entry: %+v", e)
		}
	}
}

func TestReadWriteTextAndConflict(t *testing.T) {
	m := newTestModule(t)
	p := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(p, []byte("line1\r\nline2\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tf, err := m.ReadText(p)
	if err != nil {
		t.Fatal(err)
	}
	if !tf.CRLF || tf.Content != "line1\nline2\n" {
		t.Fatalf("unexpected TextFile: %+v", tf)
	}

	// External modification triggers conflict unless force=true.
	if err := os.WriteFile(p, []byte("changed outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	tf.Content = "mine\n"
	if _, err := m.WriteText(tf, false); !errors.Is(err, textfile.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}

	saved, err := m.WriteText(tf, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "mine\r\n" {
		t.Fatalf("raw content = %q, want CRLF preserved", string(raw))
	}
	if saved.Size != int64(len(raw)) {
		t.Fatalf("saved.Size = %d, want %d", saved.Size, len(raw))
	}
}

func waitTransfers(t *testing.T, m *Module, ids []string) map[string]xfer.Transfer {
	t.Helper()
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got := map[string]xfer.Transfer{}
		done := 0
		for _, tr := range m.Transfers() {
			if want[tr.ID] {
				got[tr.ID] = tr
				if tr.State == "done" || tr.State == "error" || tr.State == "canceled" {
					done++
				}
			}
		}
		if done == len(ids) {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("transfers did not finish in time")
	return nil
}

func TestCopyInAndOut(t *testing.T) {
	m := newTestModule(t)
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	// File + nested folder
	srcFile := filepath.Join(srcDir, "hello.txt")
	if err := os.WriteFile(srcFile, []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(srcDir, "pkg", "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "data.bin"), []byte{1, 2, 3, 4}, 0o644); err != nil {
		t.Fatal(err)
	}

	ids, err := m.CopyIn("local:t1", []string{srcFile, filepath.Join(srcDir, "pkg")}, dstDir)
	if err != nil {
		t.Fatal(err)
	}
	res := waitTransfers(t, m, ids)
	for _, tr := range res {
		if tr.State != "done" {
			t.Fatalf("transfer failed: %+v", tr)
		}
	}
	got, err := os.ReadFile(filepath.Join(dstDir, "hello.txt"))
	if err != nil || string(got) != "world" {
		t.Fatalf("copied file = %q, err=%v", string(got), err)
	}
	gotBin, err := os.ReadFile(filepath.Join(dstDir, "pkg", "sub", "data.bin"))
	if err != nil || len(gotBin) != 4 {
		t.Fatalf("copied nested file = %v, err=%v", gotBin, err)
	}

	// Copying a folder into itself must fail cleanly.
	badIDs, err := m.CopyOut("local:t1", []string{filepath.Join(dstDir, "pkg")}, filepath.Join(dstDir, "pkg", "sub"))
	if err != nil {
		t.Fatal(err)
	}
	badRes := waitTransfers(t, m, badIDs)
	if badRes[badIDs[0]].State != "error" {
		t.Fatalf("expected error copying folder into itself, got %+v", badRes[badIDs[0]])
	}
}
