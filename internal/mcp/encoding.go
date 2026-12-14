package mcp

import (
	"bytes"
	"io"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/encoding/traditionalchinese"
)

const maxUTF8LineBuffer = 64 * 1024

// utf8LineWriter buffers incoming bytes by line and converts non-UTF-8
// Big5/CP950 lines to UTF-8 before forwarding to dst.
type utf8LineWriter struct {
	mu  sync.Mutex
	dst io.Writer
	buf bytes.Buffer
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
	return len(p), nil
}

// Flush decodes and writes any remaining partial line buffered in w.
func (w *utf8LineWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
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
