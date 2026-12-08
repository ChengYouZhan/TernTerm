package adb

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"freextern/internal/fakesh"
	"freextern/internal/textfile"
	"freextern/internal/xfer"
)

// fakeADB is an adb server with one device whose file system is a temp dir.
// It speaks the smart-socket protocol, the sync: service and shell v2 (raw).
type fakeADB struct {
	ln    net.Listener
	root  string
	sh    *fakesh.Shell
	noV2  bool // behave like Android < 7
	wg    sync.WaitGroup
	links map[string]string // device path -> target (symlinks; Windows has none for tests)
}

func startFakeADB(t *testing.T) *fakeADB {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeADB{ln: ln, root: t.TempDir(), links: map[string]string{}}
	f.sh = &fakesh.Shell{Local: f.local, Tools: []string{"tar", "du"}}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	t.Cleanup(func() { ln.Close(); f.wg.Wait() })
	return f
}

func (f *fakeADB) local(p string) string {
	for l, target := range f.links {
		if p == l || strings.HasPrefix(p, l+"/") {
			p = target + strings.TrimPrefix(p, l)
		}
	}
	return filepath.Join(f.root, filepath.FromSlash(p))
}

func (f *fakeADB) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	for {
		req, err := adbReadMsg(r)
		if err != nil {
			return
		}
		switch {
		case req == "host:transport:dev1":
			io.WriteString(c, "OKAY")
		case req == "sync:":
			io.WriteString(c, "OKAY")
			f.serveSync(r, c)
			return
		case strings.HasPrefix(req, "shell,v2,raw:") && !f.noV2:
			io.WriteString(c, "OKAY")
			f.serveShell(r, c, strings.TrimPrefix(req, "shell,v2,raw:"))
			return
		case strings.HasPrefix(req, "exec:"):
			io.WriteString(c, "OKAY")
			var out bytes.Buffer
			f.sh.Run(strings.TrimSuffix(strings.TrimPrefix(req, "exec:"), " 2>&1"), nil, &out, &out)
			c.Write(out.Bytes())
			return
		default:
			fmt.Fprintf(c, "FAIL%04x%s", len("unknown: "+req), "unknown: "+req)
			return
		}
	}
}

func (f *fakeADB) serveShell(r *bufio.Reader, c net.Conn, cmd string) {
	pr, pw := io.Pipe()
	go func() {
		for {
			id, data, err := readPacket(r)
			if err != nil || id == idCloseStdin {
				pw.Close()
				return
			}
			pw.Write(data)
		}
	}()
	var stdout, stderr bytes.Buffer
	code := f.sh.Run(cmd, pr, &stdout, &stderr)
	pr.Close()
	for b := stdout.Bytes(); len(b) > 0; {
		n := min(len(b), 4096)
		writePacket(c, idStdout, b[:n])
		b = b[n:]
	}
	if stderr.Len() > 0 {
		writePacket(c, idStderr, stderr.Bytes())
	}
	writePacket(c, idExit, []byte{byte(code)})
}

func (f *fakeADB) serveSync(r *bufio.Reader, c net.Conn) {
	put := func(id string, words ...uint32) {
		b := []byte(id)
		for _, w := range words {
			b = binary.LittleEndian.AppendUint32(b, w)
		}
		c.Write(b)
	}
	fail := func(msg string) { put("FAIL", uint32(len(msg))); io.WriteString(c, msg) }
	statOf := func(fi os.FileInfo) (mode, size, mtime uint32) {
		mode = uint32(fi.Mode().Perm())
		if fi.IsDir() {
			mode |= sIFDIR
		} else {
			mode |= sIFREG
		}
		return mode, uint32(fi.Size()), uint32(fi.ModTime().Unix())
	}
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return
		}
		id, n := string(hdr[:4]), binary.LittleEndian.Uint32(hdr[4:])
		arg := make([]byte, n)
		io.ReadFull(r, arg)
		p := string(arg)
		switch id {
		case "QUIT":
			return
		case "STAT":
			if _, ok := f.links[p]; ok {
				put("STAT", sIFLNK|0o777, 10, 1)
				continue
			}
			fi, err := os.Stat(f.local(p))
			if err != nil {
				put("STAT", 0, 0, 0)
				continue
			}
			put("STAT", func() []uint32 { a, b, c := statOf(fi); return []uint32{a, b, c} }()...)
		case "LIST":
			ents, _ := os.ReadDir(f.local(p))
			for _, e := range ents {
				fi, _ := e.Info()
				m, s, t := statOf(fi)
				put("DENT", m, s, t, uint32(len(e.Name())))
				io.WriteString(c, e.Name())
			}
			if strings.TrimSuffix(p, "/") == "" {
				for l := range f.links {
					name := strings.TrimPrefix(l, "/")
					put("DENT", sIFLNK|0o777, 10, 1, uint32(len(name)))
					io.WriteString(c, name)
				}
			}
			put("DONE", 0, 0, 0, 0)
		case "RECV":
			b, err := os.ReadFile(f.local(p))
			if err != nil {
				fail("No such file or directory")
				continue
			}
			for len(b) > 0 {
				k := min(len(b), syncMaxChunk)
				put("DATA", uint32(k))
				c.Write(b[:k])
				b = b[k:]
			}
			put("DONE", 0)
		case "SEND":
			i := strings.LastIndexByte(p, ',')
			dst := p[:i]
			mode, _ := strconv.Atoi(p[i+1:])
			var body bytes.Buffer
			var mtime uint32
			for {
				io.ReadFull(r, hdr[:])
				k := binary.LittleEndian.Uint32(hdr[4:])
				if string(hdr[:4]) == "DONE" {
					mtime = k
					break
				}
				io.CopyN(&body, r, int64(k))
			}
			lp := f.local(dst)
			if err := os.WriteFile(lp, body.Bytes(), os.FileMode(mode&0o777)); err != nil {
				fail(err.Error())
				continue
			}
			ts := time.Unix(int64(mtime), 0)
			os.Chtimes(lp, ts, ts)
			put("OKAY", 0)
		default:
			fail("bad id " + id)
		}
	}
}

type adbDone chan xfer.Transfer

func (d adbDone) Emit(name string, data ...any) {
	if t, ok := data[0].(xfer.Transfer); ok && name == xfer.EventTransfer &&
		(t.State == "done" || t.State == "error" || t.State == "canceled") {
		d <- t
	}
}

func newFilesModule(t *testing.T, f *fakeADB) (*Module, adbDone) {
	t.Helper()
	d := make(adbDone, 8)
	m := &Module{addr: f.ln.Addr().String(), xfers: xfer.NewQueue("a", d, 2), toolCache: map[string]map[string]bool{}}
	m.ctx = context.Background()
	return m, d
}

func waitXfer(t *testing.T, d adbDone) xfer.Transfer {
	t.Helper()
	select {
	case tr := <-d:
		return tr
	case <-time.After(10 * time.Second):
		t.Fatal("transfer did not finish")
		return xfer.Transfer{}
	}
}

func TestADBFiles(t *testing.T) {
	f := startFakeADB(t)
	m, d := newFilesModule(t, f)
	os.MkdirAll(filepath.Join(f.root, "storage", "emulated", "0"), 0o755)
	f.links["/sdcard"] = "/storage/emulated/0"

	home, err := m.Home("dev1")
	if err != nil || home != "/sdcard" {
		t.Fatalf("Home = %q, %v", home, err)
	}
	// "/" lists sdcard as a link that leads to a folder.
	list, err := m.List("dev1", "/")
	if err != nil {
		t.Fatal(err)
	}
	var sd *Entry
	for i := range list {
		if list[i].Name == "sdcard" {
			sd = &list[i]
		}
	}
	if sd == nil || !sd.IsLink || !sd.IsDir {
		t.Fatalf("sdcard entry = %+v in %+v", sd, list)
	}

	// Single file round trip (larger than one 64 KB sync chunk).
	local := t.TempDir()
	big := bytes.Repeat([]byte("0123456789abcdef"), 20000)
	os.WriteFile(filepath.Join(local, "big.bin"), big, 0o644)
	m.Upload("dev1", []string{filepath.Join(local, "big.bin")}, "/sdcard")
	if tr := waitXfer(t, d); tr.State != "done" || tr.Engine != engineSync || tr.Bytes != int64(len(big)) {
		t.Fatalf("upload = %+v", tr)
	}
	out := t.TempDir()
	m.Download("dev1", []string{"/sdcard/big.bin"}, out)
	if tr := waitXfer(t, d); tr.State != "done" {
		t.Fatalf("download = %+v", tr)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "big.bin")); !bytes.Equal(b, big) {
		t.Fatal("downloaded file differs")
	}

	// Folder round trip goes through tar.
	src := filepath.Join(local, "photos")
	for i := 0; i < 20; i++ {
		p := filepath.Join(src, "2026", fmt.Sprintf("img%02d.jpg", i))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte{byte(i)}, 0o644)
	}
	m.Upload("dev1", []string{src}, "/sdcard")
	if tr := waitXfer(t, d); tr.State != "done" || tr.Engine != engineTar {
		t.Fatalf("folder upload = %+v", tr)
	}
	m.Download("dev1", []string{"/sdcard/photos"}, out)
	if tr := waitXfer(t, d); tr.State != "done" || tr.Engine != engineTar {
		t.Fatalf("folder download = %+v", tr)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "photos", "2026", "img07.jpg")); !bytes.Equal(b, []byte{7}) {
		t.Fatalf("downloaded folder file = %v", b)
	}

	// Built-in editor: CRLF kept, conflict detected.
	os.WriteFile(f.local("/sdcard/a.conf"), []byte("x=1\r\ny=2\r\n"), 0o644)
	tf, err := m.ReadText("dev1", "/sdcard/a.conf")
	if err != nil || tf.Content != "x=1\ny=2\n" || !tf.CRLF {
		t.Fatalf("ReadText = %+v, %v", tf, err)
	}
	tf.Content = "x=3\n"
	if tf, err = m.WriteText("dev1", tf, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.local("/sdcard/a.conf")); string(b) != "x=3\r\n" {
		t.Fatalf("saved = %q", b)
	}
	os.WriteFile(f.local("/sdcard/a.conf"), []byte("changed elsewhere"), 0o644)
	if _, err := m.WriteText("dev1", tf, false); !errors.Is(err, textfile.ErrConflict) {
		t.Fatalf("WriteText after outside change = %v, want conflict", err)
	}

	// mkdir / rename / delete via shell commands.
	if err := m.Mkdir("dev1", "/sdcard/new"); err != nil {
		t.Fatal(err)
	}
	if err := m.Mkdir("dev1", "/sdcard/new"); err == nil {
		t.Fatal("mkdir of an existing folder should fail with the shell's error")
	}
	if err := m.Rename("dev1", "/sdcard/new", "/sdcard/renamed"); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove("dev1", "/sdcard/photos"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.local("/sdcard/photos")); err == nil {
		t.Fatal("folder not deleted")
	}
	if err := m.Remove("dev1", "/"); err == nil {
		t.Fatal("deleting / must be refused")
	}
}

// Devices without shell v2 (Android < 7) still transfer folders, file by file.
func TestADBFolderWithoutShellV2(t *testing.T) {
	f := startFakeADB(t)
	f.noV2 = true
	m, d := newFilesModule(t, f)
	os.MkdirAll(filepath.Join(f.root, "data", "dir", "sub"), 0o755)
	os.WriteFile(filepath.Join(f.root, "data", "dir", "sub", "a.txt"), []byte("hi"), 0o644)
	out := t.TempDir()
	m.Download("dev1", []string{"/data/dir"}, out)
	if tr := waitXfer(t, d); tr.State != "done" || tr.Engine != engineSync {
		t.Fatalf("download = %+v", tr)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "dir", "sub", "a.txt")); string(b) != "hi" {
		t.Fatalf("file = %q", b)
	}
	src := filepath.Join(t.TempDir(), "up")
	os.MkdirAll(filepath.Join(src, "inner"), 0o755)
	os.WriteFile(filepath.Join(src, "inner", "b.txt"), []byte("yo"), 0o644)
	m.Upload("dev1", []string{src}, "/data")
	if tr := waitXfer(t, d); tr.State != "done" || tr.Engine != engineSync {
		t.Fatalf("upload = %+v", tr)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "data", "up", "inner", "b.txt")); string(b) != "yo" {
		t.Fatalf("uploaded = %q", b)
	}
}
