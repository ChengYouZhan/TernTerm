// Package adb talks to the local adb server (Android platform-tools) over its
// TCP "smart socket" protocol on 127.0.0.1:5037. No adb.exe parsing.
//
// Protocol reference: AOSP packages/modules/adb/{SERVICES,protocol}.txt
package adb

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

const DefaultAddr = "127.0.0.1:5037"

// conn is one connection to the adb server.
type conn struct {
	net.Conn
	r *bufio.Reader
}

func dial(ctx context.Context, addr string) (*conn, error) {
	var d net.Dialer
	dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c, err := d.DialContext(dctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("adb server not reachable at %s (is adb installed / running?): %w", addr, err)
	}
	return &conn{Conn: c, r: bufio.NewReader(c)}, nil
}

// Read goes through the buffered reader so no bytes are lost after status reads.
func (c *conn) Read(p []byte) (int, error) { return c.r.Read(p) }

// call sends a request and waits for OKAY.
func (c *conn) call(req string) error {
	if err := adbRequest(c.Conn, req); err != nil {
		return err
	}
	return adbStatus(c.r)
}

// dialDevice opens a connection switched to the given device's transport.
func dialDevice(ctx context.Context, addr, serial string) (*conn, error) {
	c, err := dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	if err := c.call("host:transport:" + serial); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// adbRequest sends one smart-socket request: 4 hex digits length + payload.
func adbRequest(w io.Writer, req string) error {
	_, err := fmt.Fprintf(w, "%04x%s", len(req), req)
	return err
}

// adbStatus reads OKAY, or FAIL followed by a length-prefixed message.
func adbStatus(r *bufio.Reader) error {
	st := make([]byte, 4)
	if _, err := io.ReadFull(r, st); err != nil {
		return err
	}
	switch string(st) {
	case "OKAY":
		return nil
	case "FAIL":
		msg, err := adbReadMsg(r)
		if err != nil {
			return err
		}
		return fmt.Errorf("adb: %s", msg)
	default:
		return fmt.Errorf("adb: unexpected status %q", st)
	}
}

func adbReadMsg(r *bufio.Reader) (string, error) {
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return "", err
	}
	n, err := strconv.ParseUint(string(hdr), 16, 32)
	if err != nil {
		return "", fmt.Errorf("adb: bad length %q", hdr)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}
