package adb

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
)

// The adb "sync:" service moves files. After switching a connection to it,
// every request is a 4-byte id + little-endian uint32 + payload:
//
//	STAT path -> "STAT" mode size mtime           (3 x uint32, no length)
//	LIST path -> "DENT" mode size mtime namelen name ... then "DONE"
//	RECV path -> "DATA" len bytes ... then "DONE"
//	SEND "path,mode" + "DATA" len bytes ... + "DONE" mtime -> "OKAY" | "FAIL"
//	any       -> "FAIL" len message
//
// Reference: AOSP packages/modules/adb/SYNC.TXT. Sizes are 32-bit in this
// (v1) protocol, so files over 4 GB report a wrong size; transfers still work.

const syncMaxChunk = 64 * 1024

// Unix file type bits as sent by adbd.
const (
	sIFMT  = 0o170000
	sIFDIR = 0o040000
	sIFREG = 0o100000
	sIFLNK = 0o120000
)

type syncConn struct {
	c    *conn
	stop func() bool // unregisters the cancel hook
}

func openSync(ctx context.Context, addr, serial string) (*syncConn, error) {
	c, err := dialDevice(ctx, addr, serial)
	if err != nil {
		return nil, err
	}
	if err := c.call("sync:"); err != nil {
		c.Close()
		return nil, err
	}
	// Cancel by closing the socket: every blocked read/write then fails.
	stop := context.AfterFunc(ctx, func() { c.Close() })
	return &syncConn{c: c, stop: stop}, nil
}

func (s *syncConn) Close() error {
	s.stop()
	s.send("QUIT", nil)
	return s.c.Close()
}

func (s *syncConn) send(id string, data []byte) error {
	hdr := make([]byte, 8, 8+len(data))
	copy(hdr, id)
	binary.LittleEndian.PutUint32(hdr[4:], uint32(len(data)))
	_, err := s.c.Conn.Write(append(hdr, data...))
	return err
}

// header reads an id and the uint32 after it.
func (s *syncConn) header() (string, uint32, error) {
	var b [8]byte
	if _, err := io.ReadFull(s.c, b[:]); err != nil {
		return "", 0, err
	}
	return string(b[:4]), binary.LittleEndian.Uint32(b[4:]), nil
}

func (s *syncConn) words(n int) ([]uint32, error) {
	b := make([]byte, 4*n)
	if _, err := io.ReadFull(s.c, b); err != nil {
		return nil, err
	}
	w := make([]uint32, n)
	for i := range w {
		w[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return w, nil
}

// failure reads the message of a FAIL reply whose length was n.
func (s *syncConn) failure(n uint32) error {
	if n > 64*1024 {
		return errors.New("adb sync: failed")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(s.c, b); err != nil {
		return err
	}
	return fmt.Errorf("adb: %s", b)
}

func checkPath(p string) error {
	if len(p) > 1024 {
		return errors.New("adb: path too long (max 1024 bytes)")
	}
	return nil
}

type syncStat struct {
	Mode, Size, MTime uint32
}

func (st syncStat) exists() bool { return st.Mode != 0 || st.Size != 0 || st.MTime != 0 }
func (st syncStat) isDir() bool  { return st.Mode&sIFMT == sIFDIR }
func (st syncStat) isReg() bool  { return st.Mode&sIFMT == sIFREG }
func (st syncStat) isLink() bool { return st.Mode&sIFMT == sIFLNK }

// stat is lstat-like (a symlink reports itself). A missing file returns
// fs.ErrNotExist.
func (s *syncConn) stat(p string) (syncStat, error) {
	if err := checkPath(p); err != nil {
		return syncStat{}, err
	}
	if err := s.send("STAT", []byte(p)); err != nil {
		return syncStat{}, err
	}
	id, mode, err := s.header()
	if err != nil {
		return syncStat{}, err
	}
	if id == "FAIL" {
		return syncStat{}, s.failure(mode)
	}
	if id != "STAT" {
		return syncStat{}, fmt.Errorf("adb sync: unexpected %q", id)
	}
	w, err := s.words(2)
	if err != nil {
		return syncStat{}, err
	}
	st := syncStat{Mode: mode, Size: w[0], MTime: w[1]}
	if !st.exists() {
		return st, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	return st, nil
}

// linksToDir reports whether the symlink p points to a folder (e.g. /sdcard).
// STAT is lstat-like, but a trailing slash makes the kernel follow the link.
func (s *syncConn) linksToDir(p string) bool {
	st, err := s.stat(strings.TrimSuffix(p, "/") + "/")
	return err == nil && st.isDir()
}

type dent struct {
	Name string
	syncStat
}

func (s *syncConn) list(dir string) ([]dent, error) {
	if err := checkPath(dir); err != nil {
		return nil, err
	}
	if err := s.send("LIST", []byte(dir)); err != nil {
		return nil, err
	}
	var out []dent
	for {
		id, mode, err := s.header()
		if err != nil {
			return nil, err
		}
		switch id {
		case "DONE":
			if _, err := s.words(3); err != nil {
				return nil, err
			}
			return out, nil
		case "FAIL":
			return nil, s.failure(mode)
		case "DENT":
			w, err := s.words(3)
			if err != nil {
				return nil, err
			}
			if w[2] > 4096 {
				return nil, errors.New("adb sync: bad name length")
			}
			name := make([]byte, w[2])
			if _, err := io.ReadFull(s.c, name); err != nil {
				return nil, err
			}
			if n := string(name); n != "." && n != ".." {
				out = append(out, dent{Name: n, syncStat: syncStat{Mode: mode, Size: w[0], MTime: w[1]}})
			}
		default:
			return nil, fmt.Errorf("adb sync: unexpected %q", id)
		}
	}
}

// recv copies a device file into w.
func (s *syncConn) recv(p string, w io.Writer) error {
	if err := checkPath(p); err != nil {
		return err
	}
	if err := s.send("RECV", []byte(p)); err != nil {
		return err
	}
	buf := make([]byte, syncMaxChunk)
	for {
		id, n, err := s.header()
		if err != nil {
			return err
		}
		switch id {
		case "DONE":
			return nil
		case "FAIL":
			return s.failure(n)
		case "DATA":
			if n > syncMaxChunk {
				return errors.New("adb sync: chunk too large")
			}
			if _, err := io.ReadFull(s.c, buf[:n]); err != nil {
				return err
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
		default:
			return fmt.Errorf("adb sync: unexpected %q", id)
		}
	}
}

// sendFile writes r to a device file (created or truncated) with the given
// permission bits and modification time.
func (s *syncConn) sendFile(p string, perm fs.FileMode, mtime uint32, r io.Reader) error {
	if err := checkPath(p); err != nil {
		return err
	}
	spec := p + "," + strconv.Itoa(int(sIFREG|uint32(perm.Perm())))
	if err := s.send("SEND", []byte(spec)); err != nil {
		return err
	}
	buf := make([]byte, syncMaxChunk)
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			if err := s.send("DATA", buf[:n]); err != nil {
				return err
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			// Abandon the stream: the half-written file stays, as with `adb push`.
			return rerr
		}
	}
	var done [8]byte
	copy(done[:], "DONE")
	binary.LittleEndian.PutUint32(done[4:], mtime)
	if _, err := s.c.Conn.Write(done[:]); err != nil {
		return err
	}
	id, n, err := s.header()
	if err != nil {
		return err
	}
	switch id {
	case "OKAY":
		return nil
	case "FAIL":
		return s.failure(n)
	}
	return fmt.Errorf("adb sync: unexpected %q", id)
}
