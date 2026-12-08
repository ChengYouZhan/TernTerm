package adb

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"sync"
)

// shell v2 packet ids (adb shell_protocol.h).
const (
	idStdin      = 0
	idStdout     = 1
	idStderr     = 2
	idExit       = 3
	idCloseStdin = 4
	idWindowSize = 5
)

// openShell starts an interactive shell on a device. It prefers the shell v2
// protocol (separate exit code, window-size changes) and falls back to the
// legacy raw "shell:" stream on old devices.
func openShell(ctx context.Context, addr, serial string, cols, rows int) (*shell, error) {
	c, err := dialDevice(ctx, addr, serial)
	if err != nil {
		return nil, err
	}
	if err := c.call("shell,v2,TERM=xterm-256color,pty:"); err == nil {
		s := &shell{c: c, v2: true}
		_ = s.Resize(cols, rows)
		return s, nil
	}
	c.Close()

	c, err = dialDevice(ctx, addr, serial)
	if err != nil {
		return nil, err
	}
	if err := c.call("shell:"); err != nil {
		c.Close()
		return nil, err
	}
	return &shell{c: c}, nil
}

type shell struct {
	c  *conn
	v2 bool

	rmu     sync.Mutex
	pending []byte // rest of the current stdout/stderr packet
	exit    int    // exit code from an idExit packet, -1 if none
	gotExit bool

	wmu sync.Mutex
}

func (s *shell) Read(p []byte) (int, error) {
	if !s.v2 {
		return s.c.Read(p)
	}
	s.rmu.Lock()
	defer s.rmu.Unlock()
	for len(s.pending) == 0 {
		if s.gotExit {
			return 0, io.EOF
		}
		id, data, err := readPacket(s.c)
		if err != nil {
			return 0, err
		}
		switch id {
		case idStdout, idStderr:
			s.pending = data
		case idExit:
			s.gotExit = true
			if len(data) > 0 {
				s.exit = int(data[0])
			}
		}
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	return n, nil
}

func (s *shell) Write(p []byte) (int, error) {
	if !s.v2 {
		return s.c.Write(p)
	}
	if err := s.send(idStdin, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s *shell) Resize(cols, rows int) error {
	if !s.v2 || cols <= 0 || rows <= 0 {
		return nil
	}
	return s.send(idWindowSize, []byte(fmt.Sprintf("%dx%d,0x0", rows, cols)))
}

// Wait is called by the terminal manager after Read returned an error.
func (s *shell) Wait() error {
	s.rmu.Lock()
	defer s.rmu.Unlock()
	if s.gotExit && s.exit != 0 {
		return fmt.Errorf("exit status %d", s.exit)
	}
	return nil
}

func (s *shell) Close() error { return s.c.Close() }

func (s *shell) send(id byte, data []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return writePacket(s.c.Conn, id, data)
}

func writePacket(w io.Writer, id byte, data []byte) error {
	hdr := [5]byte{id}
	binary.LittleEndian.PutUint32(hdr[1:], uint32(len(data)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func readPacket(r io.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.LittleEndian.Uint32(hdr[1:])
	if n > 16<<20 {
		return 0, nil, fmt.Errorf("adb: shell packet too large (%d)", n)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return 0, nil, err
	}
	return hdr[0], data, nil
}
