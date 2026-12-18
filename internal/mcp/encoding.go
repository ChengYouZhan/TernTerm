package mcp

import (
	"bytes"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/traditionalchinese"
)

const maxUTF8LineBuffer = 64 * 1024

// partialLineFlushDelay is how long output must pause before an unfinished
// line (a prompt such as "Continue? [y/N] ", a progress bar) is forwarded
// without waiting for its newline, so job follow and the AI Exec tab show it.
const partialLineFlushDelay = 200 * time.Millisecond

// utf8LineWriter buffers incoming bytes by line and converts non-UTF-8
// Big5/CP950 lines to UTF-8 before forwarding to dst. A partial line is
// forwarded once output has been idle for partialLineFlushDelay, but only
// when it is valid UTF-8: a Big5 line, or one ending mid-character, waits
// for its newline so it is never decoded in pieces.
type utf8LineWriter struct {
	mu   sync.Mutex
	dst  io.Writer
	buf  bytes.Buffer
	idle *time.Timer // runs flushIdle; created on first partial line
}

func newUTF8LineWriter(dst io.Writer) *utf8LineWriter {
	return &utf8LineWriter{dst: dst}
}

func (w *utf8LineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.buf.Write(p)
	for {
		idx := bytes.IndexByte(w.buf.Bytes(), '\n')
		if idx < 0 {
			break
		}
		line := append([]byte(nil), w.buf.Next(idx+1)...)
		if _, err := w.dst.Write(decodeLineToUTF8(line)); err != nil {
			return len(p), err
		}
	}
	if w.buf.Len() > maxUTF8LineBuffer {
		if err := w.drainLocked(); err != nil {
			return len(p), err
		}
	}
	if w.buf.Len() > 0 {
		// time.AfterFunc runs flushIdle on its own goroutine; Reset pushes
		// the deadline back on every write, so it fires only after a pause.
		if w.idle == nil {
			w.idle = time.AfterFunc(partialLineFlushDelay, w.flushIdle)
		} else {
			w.idle.Reset(partialLineFlushDelay)
		}
	}
	return len(p), nil
}

// flushIdle forwards a buffered partial line after output went quiet.
func (w *utf8LineWriter) flushIdle() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf.Len() == 0 || !utf8.Valid(w.buf.Bytes()) {
		return
	}
	_ = w.drainLocked()
}

// Flush decodes and writes any remaining partial line buffered in w and
// cancels a pending idle flush.
func (w *utf8LineWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.idle != nil {
		w.idle.Stop()
	}
	return w.drainLocked()
}

func (w *utf8LineWriter) drainLocked() error {
	if w.buf.Len() == 0 {
		return nil
	}
	line := append([]byte(nil), w.buf.Bytes()...)
	w.buf.Reset()
	_, err := w.dst.Write(decodeLineToUTF8(line))
	return err
}

func decodeLineToUTF8(line []byte) []byte {
	if utf8.Valid(line) {
		return line
	}
	decoded, err := traditionalchinese.Big5.NewDecoder().Bytes(line)
	if err != nil {
		return line
	}
	return decoded
}
