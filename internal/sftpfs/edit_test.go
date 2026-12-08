package sftpfs

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadWriteTextKeepsLineEndingsAndBOM(t *testing.T) {
	m, _, root := setup(t)
	home, _ := m.Home("s1")
	raw := "\xEF\xBB\xBFline1\r\nline2\r\n"
	os.WriteFile(filepath.Join(root, "win.ini"), []byte(raw), 0o644)

	tf, err := m.ReadText("s1", path.Join(home, "win.ini"))
	if err != nil {
		t.Fatal(err)
	}
	if !tf.CRLF || !tf.BOM || tf.Content != "line1\nline2\n" {
		t.Fatalf("read = %+v", tf)
	}
	tf.Content += "line3\n"
	if _, err := m.WriteText("s1", tf, false); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "win.ini"))
	if string(got) != "\xEF\xBB\xBFline1\r\nline2\r\nline3\r\n" {
		t.Fatalf("written = %q", got)
	}
}

func TestWriteTextDetectsConflict(t *testing.T) {
	m, _, root := setup(t)
	home, _ := m.Home("s1")
	p := filepath.Join(root, "a.conf")
	os.WriteFile(p, []byte("v1\n"), 0o644)
	tf, err := m.ReadText("s1", path.Join(home, "a.conf"))
	if err != nil {
		t.Fatal(err)
	}
	// Someone else edits the file on the server.
	os.WriteFile(p, []byte("changed by someone else\n"), 0o644)
	os.Chtimes(p, time.Now().Add(time.Hour), time.Now().Add(time.Hour))

	tf.Content = "mine\n"
	if _, err := m.WriteText("s1", tf, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "changed by someone else\n" {
		t.Fatal("conflicting save overwrote the server file")
	}
	// Explicit overwrite.
	if _, err := m.WriteText("s1", tf, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "mine\n" {
		t.Fatalf("forced save = %q", b)
	}
}

func TestReadTextRefusesBinaryAndHuge(t *testing.T) {
	m, _, root := setup(t)
	home, _ := m.Home("s1")
	os.WriteFile(filepath.Join(root, "x.bin"), []byte{1, 2, 0, 3}, 0o644)
	if _, err := m.ReadText("s1", path.Join(home, "x.bin")); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("binary: %v", err)
	}
	os.WriteFile(filepath.Join(root, "big.log"), make([]byte, MaxEditSize+1), 0o644)
	if _, err := m.ReadText("s1", path.Join(home, "big.log")); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("huge: %v", err)
	}
	os.WriteFile(filepath.Join(root, "big5.txt"), []byte{0xA4, 0xA4, 0xA4, 0xE5}, 0o644)
	if _, err := m.ReadText("s1", path.Join(home, "big5.txt")); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("non-utf8: %v", err)
	}
}

type editWatch struct{ ch chan ExternalEdit }

func (e editWatch) Emit(name string, data ...any) {
	if name == EventEdit {
		e.ch <- data[0].(ExternalEdit)
	}
}

func waitEditState(t *testing.T, ch chan ExternalEdit, state string) ExternalEdit {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e := <-ch:
			if e.State == state {
				return e
			}
		case <-deadline:
			t.Fatalf("never reached state %q", state)
		}
	}
}

func TestExternalEditSyncsOnSave(t *testing.T) {
	m, _, root := setup(t)
	ew := editWatch{ch: make(chan ExternalEdit, 64)}
	m.emit = ew
	m.ext.root = t.TempDir()
	m.ext.delay = 50 * time.Millisecond
	var opened []string
	m.SetOpener(func(p string) error { opened = append(opened, p); return nil })

	home, _ := m.Home("s1")
	remote := filepath.Join(root, "app.conf")
	os.WriteFile(remote, []byte("port=80\n"), 0o644)

	ed, err := m.EditExternal("s1", path.Join(home, "app.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != ed.LocalPath {
		t.Fatalf("opened = %v", opened)
	}
	if b, _ := os.ReadFile(ed.LocalPath); string(b) != "port=80\n" {
		t.Fatalf("local copy = %q", b)
	}

	// The user saves in their editor -> uploaded.
	os.WriteFile(ed.LocalPath, []byte("port=8080\n"), 0o644)
	waitEditState(t, ew.ch, "synced")
	if b, _ := os.ReadFile(remote); string(b) != "port=8080\n" {
		t.Fatalf("server copy = %q", b)
	}

	// Server changes behind our back, then the user saves again -> conflict.
	os.WriteFile(remote, []byte("port=9999 # ops\n"), 0o644)
	os.Chtimes(remote, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	os.WriteFile(ed.LocalPath, []byte("port=8081\n"), 0o644)
	waitEditState(t, ew.ch, "conflict")
	if b, _ := os.ReadFile(remote); string(b) != "port=9999 # ops\n" {
		t.Fatal("conflicting save overwrote the server")
	}

	// "Reload" takes the server version.
	if err := m.ResolveExternal(ed.ID, "reload"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(ed.LocalPath); string(b) != "port=9999 # ops\n" {
		t.Fatalf("reloaded local copy = %q", b)
	}

	// Editing the same file again re-uses the session.
	again, err := m.EditExternal("s1", path.Join(home, "app.conf"))
	if err != nil || again.ID != ed.ID {
		t.Fatalf("second open = %+v, %v", again, err)
	}

	m.StopExternal(ed.ID)
	if _, err := os.Stat(ed.LocalPath); err == nil {
		t.Fatal("temp copy not removed")
	}
	if len(m.ExternalEdits()) != 0 {
		t.Fatal("edit still listed")
	}
}

func TestSafeLocalName(t *testing.T) {
	for in, want := range map[string]string{"a:b?.conf": "a_b_.conf", "con.": "con", "": "file", "ok.txt": "ok.txt"} {
		if got := safeLocalName(in); got != want {
			t.Errorf("safeLocalName(%q) = %q, want %q", in, got, want)
		}
	}
}
