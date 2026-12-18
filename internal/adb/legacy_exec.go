package adb

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
)

// legacyMaxRequest bounds the service request sent to a device without shell
// v2. Old adbd (protocol v1) carries the whole "shell:<command>" string in one
// 4096-byte packet, so longer commands are refused up front with a clear error
// instead of failing obscurely on the device.
const legacyMaxRequest = 4000

// exitMarkerPrefix starts the line the wrapped command prints last, carrying
// its exit status. A random nonce follows so command output cannot fake it.
const exitMarkerPrefix = "__TERNTERM_EXIT_"

// errLegacyCommandTooLong is returned when a command does not fit a legacy
// device's service request.
var errLegacyCommandTooLong = errors.New("adb: command too long for a device without shell protocol v2 (Android < 7)")

// execLegacyStream runs cmd on a device that lacks shell v2 (Android < 7).
// Such devices have no separate stderr channel and no exit status, so:
//   - the command runs as "( cmd ) </dev/null 2>&1", merging stderr into
//     stdout (Stderr stays empty) and never waiting on stdin;
//   - it then prints "\n__TERNTERM_EXIT_<nonce>__<status>", which is parsed
//     and removed from the output.
//
// It tries "exec:" first (Android 5-6: raw, no pty) and falls back to
// "shell:" (Android 4: runs on a pty, so "\r\n" is turned back into "\n").
func execLegacyStream(ctx context.Context, addr, serial, cmd string, maxBytes int, onStdout io.Writer, start time.Time) (ExecResult, error) {
	nonce, err := newNonce()
	if err != nil {
		return ExecResult{}, err
	}
	wrapped := "( " + cmd + "\n) </dev/null 2>&1; __tt=$?; echo; echo " + exitMarkerPrefix + nonce + "__$__tt"
	if len("shell:"+wrapped) > legacyMaxRequest {
		return ExecResult{}, fmt.Errorf("%w: %d bytes, limit about %d; upload a script file and run it instead", errLegacyCommandTooLong, len(wrapped), legacyMaxRequest-len("shell:"))
	}

	c, pty, err := openLegacyExec(ctx, addr, serial, wrapped)
	if err != nil {
		return ExecResult{}, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()

	stdout := &limitedBuf{max: maxBytes}
	var sink io.Writer = stdout
	if onStdout != nil {
		sink = io.MultiWriter(stdout, onStdout)
	}
	marker := &exitMarkerWriter{dst: sink, marker: []byte("\n" + exitMarkerPrefix + nonce + "__")}
	var w io.Writer = marker
	var crlf *crlfWriter
	if pty {
		crlf = &crlfWriter{dst: marker}
		w = crlf
	}
	_, copyErr := io.Copy(w, c)
	if crlf != nil {
		crlf.Flush()
	}
	code, gotExit := marker.finish()

	res := ExecResult{
		Stdout:          stdout.buf.String(),
		ExitCode:        code,
		StdoutTruncated: stdout.truncated,
		DurationMs:      time.Since(start).Milliseconds(),
	}
	if gotExit {
		return res, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		return res, nil
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if copyErr != nil {
		return res, copyErr
	}
	return res, errors.New("adb: command ended without reporting an exit status")
}

// openLegacyExec opens "exec:" or, if the device refuses it, "shell:" and
// reports whether the stream runs on a pty.
func openLegacyExec(ctx context.Context, addr, serial, wrapped string) (*conn, bool, error) {
	c, err := dialDevice(ctx, addr, serial)
	if err != nil {
		return nil, false, err
	}
	if err := c.call("exec:" + wrapped); err == nil {
		return c, false, nil
	}
	c.Close()
	c, err = dialDevice(ctx, addr, serial)
	if err != nil {
		return nil, false, err
	}
	if err := c.call("shell:" + wrapped); err != nil {
		c.Close()
		return nil, false, err
	}
	return c, true, nil
}

func newNonce() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// exitMarkerWriter forwards output to dst until it sees marker, and keeps
// what follows it (the exit status). Bytes that might be the start of the
// marker are held back until it is clear they are not.
type exitMarkerWriter struct {
	dst     io.Writer
	marker  []byte
	pending []byte
	found   bool
	tail    []byte
}

func (w *exitMarkerWriter) Write(p []byte) (int, error) {
	if w.found {
		w.tail = append(w.tail, p...)
		return len(p), nil
	}
	w.pending = append(w.pending, p...)
	if i := bytes.Index(w.pending, w.marker); i >= 0 {
		if _, err := w.dst.Write(w.pending[:i]); err != nil {
			return len(p), err
		}
		w.tail = append(w.tail, w.pending[i+len(w.marker):]...)
		w.pending = nil
		w.found = true
		return len(p), nil
	}
	// Hold back the longest suffix that is a prefix of the marker.
	keep := 0
	for k := min(len(w.marker)-1, len(w.pending)); k > 0; k-- {
		if bytes.HasPrefix(w.marker, w.pending[len(w.pending)-k:]) {
			keep = k
			break
		}
	}
	if n := len(w.pending) - keep; n > 0 {
		if _, err := w.dst.Write(w.pending[:n]); err != nil {
			return len(p), err
		}
		w.pending = append([]byte(nil), w.pending[n:]...)
	}
	return len(p), nil
}

// finish flushes held-back bytes when no marker came and returns the exit
// status, or -1 and false when the command never reported one.
func (w *exitMarkerWriter) finish() (int, bool) {
	if !w.found {
		if len(w.pending) > 0 {
			_, _ = w.dst.Write(w.pending)
			w.pending = nil
		}
		return -1, false
	}
	code, err := strconv.Atoi(string(bytes.TrimSpace(w.tail)))
	if err != nil {
		return -1, false
	}
	return code, true
}

// crlfWriter turns a pty's "\r\n" (one or more \r before \n) back into "\n".
// A lone "\r" (progress bars) is kept.
type crlfWriter struct {
	dst io.Writer
	crs int // carriage returns seen but not yet written
}

func (w *crlfWriter) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p))
	for _, b := range p {
		switch {
		case b == '\r':
			w.crs++
		case b == '\n':
			w.crs = 0
			out = append(out, '\n')
		default:
			for ; w.crs > 0; w.crs-- {
				out = append(out, '\r')
			}
			out = append(out, b)
		}
	}
	if _, err := w.dst.Write(out); err != nil {
		return len(p), err
	}
	return len(p), nil
}

// Flush writes carriage returns still held at the end of the stream.
func (w *crlfWriter) Flush() {
	for ; w.crs > 0; w.crs-- {
		_, _ = w.dst.Write([]byte{'\r'})
	}
}
