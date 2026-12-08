package sftpfs

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"freextern/internal/testsshd"
)

type fixedSource struct{ c *ssh.Client }

func (f fixedSource) Client(string) (*ssh.Client, error) {
	if f.c == nil {
		return nil, errors.New("gone")
	}
	return f.c, nil
}

type done struct{ ch chan Transfer }

func (d done) Emit(name string, data ...any) {
	if name != EventTransfer {
		return
	}
	t := data[0].(Transfer)
	if t.State == "done" || t.State == "error" || t.State == "canceled" {
		d.ch <- t
	}
}

func setup(t *testing.T) (*Module, done, string) {
	t.Helper()
	return setupExec(t, nil)
}

// setupExec starts a server whose "exec" requests go to exec (nil = none).
func setupExec(t *testing.T, exec testsshd.ExecFunc) (*Module, done, string) {
	t.Helper()
	root := t.TempDir()
	srv, err := testsshd.Start(testsshd.Config{User: "u", Password: "pw", SFTPRoot: root, Exec: exec})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	sc, err := ssh.Dial("tcp", srv.Addr(), &ssh.ClientConfig{
		User: "u", Auth: []ssh.AuthMethod{ssh.Password("pw")},
		HostKeyCallback: ssh.FixedHostKey(srv.HostKey),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sc.Close() })
	d := done{ch: make(chan Transfer, 8)}
	m := New(fixedSource{sc}, d)
	m.Start(context.Background())
	t.Cleanup(func() { m.Stop() })
	return m, d, root
}

func wait(t *testing.T, d done) Transfer {
	t.Helper()
	select {
	case tr := <-d.ch:
		return tr
	case <-time.After(10 * time.Second):
		t.Fatal("transfer did not finish")
		return Transfer{}
	}
}

func TestBrowseUploadDownload(t *testing.T) {
	m, d, root := setup(t)
	home, err := m.Home("s1")
	if err != nil {
		t.Fatal(err)
	}

	// Upload one 3 MB file and one folder with a nested file.
	local := t.TempDir()
	big := make([]byte, 3<<20)
	rand.Read(big)
	os.WriteFile(filepath.Join(local, "big.bin"), big, 0o644)
	os.MkdirAll(filepath.Join(local, "dir", "sub"), 0o755)
	os.WriteFile(filepath.Join(local, "dir", "sub", "a.txt"), []byte("hello"), 0o644)

	if _, err := m.Upload("s1", []string{filepath.Join(local, "big.bin"), filepath.Join(local, "dir")}, home); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if tr := wait(t, d); tr.State != "done" || tr.Bytes != tr.Total {
			t.Fatalf("upload = %+v", tr)
		}
	}
	got, _ := os.ReadFile(filepath.Join(root, "big.bin"))
	if !bytes.Equal(got, big) {
		t.Fatal("uploaded file differs")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "dir", "sub", "a.txt")); string(b) != "hello" {
		t.Fatalf("nested file = %q", b)
	}

	// Listing: directories first.
	list, err := m.List("s1", home)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "dir" || !list[0].IsDir || list[1].Name != "big.bin" || list[1].Size != 3<<20 {
		t.Fatalf("list = %+v", list)
	}

	// Download twice: second copy must not overwrite the first.
	out := t.TempDir()
	for i := 0; i < 2; i++ {
		m.Download("s1", []string{path.Join(home, "big.bin")}, out)
		if tr := wait(t, d); tr.State != "done" {
			t.Fatalf("download = %+v", tr)
		}
	}
	for _, n := range []string{"big.bin", "big (1).bin"} {
		if b, _ := os.ReadFile(filepath.Join(out, n)); !bytes.Equal(b, big) {
			t.Fatalf("%s differs", n)
		}
	}
	m.Download("s1", []string{path.Join(home, "dir")}, out)
	if tr := wait(t, d); tr.State != "done" {
		t.Fatalf("folder download = %+v", tr)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "dir", "sub", "a.txt")); string(b) != "hello" {
		t.Fatalf("downloaded nested file = %q", b)
	}
	if _, err := os.Stat(filepath.Join(out, "big.bin.part")); err == nil {
		t.Fatal(".part file left behind")
	}

	// Mkdir, rename, remove.
	if err := m.Mkdir("s1", path.Join(home, "new")); err != nil {
		t.Fatal(err)
	}
	if err := m.Rename("s1", path.Join(home, "new"), path.Join(home, "renamed")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "renamed")); err != nil {
		t.Fatal("rename not applied")
	}
	if err := m.Remove("s1", path.Join(home, "dir")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "dir")); err == nil {
		t.Fatal("recursive remove left the folder")
	}
	if err := m.Remove("s1", "/"); err == nil {
		t.Fatal("removing / must be refused")
	}
}

func TestCancelDownload(t *testing.T) {
	m, d, root := setup(t)
	home, _ := m.Home("s1")
	big := make([]byte, 64<<20)
	os.WriteFile(filepath.Join(root, "huge.bin"), big, 0o644)
	out := t.TempDir()
	ids, _ := m.Download("s1", []string{path.Join(home, "huge.bin")}, out)
	m.CancelTransfer(ids[0])
	if tr := wait(t, d); tr.State != "canceled" {
		t.Fatalf("state = %s (%s)", tr.State, tr.Error)
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 0 {
		t.Fatalf("canceled download left files: %v", entries)
	}
}

func TestDisabledAndClosedSession(t *testing.T) {
	m := New(fixedSource{}, done{ch: make(chan Transfer, 1)})
	if _, err := m.Home("s1"); err == nil {
		t.Fatal("disabled module should refuse")
	}
	m.Start(context.Background())
	if _, err := m.List("s1", "/"); err == nil {
		t.Fatal("closed SSH session should error")
	}
}
