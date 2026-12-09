package terminal

import (
	"io"
	"sync/atomic"
	"testing"
	"time"

	"ternterm/internal/events"
)

// fakeBackend counts Close calls; a second Close is the bug that crashed
// the app (ConPTY double free).
type fakeBackend struct {
	r      *io.PipeReader
	w      *io.PipeWriter
	closes atomic.Int32
	done   chan struct{}
}

func newFake() *fakeBackend {
	r, w := io.Pipe()
	return &fakeBackend{r: r, w: w, done: make(chan struct{})}
}

func (f *fakeBackend) Read(p []byte) (int, error)  { return f.r.Read(p) }
func (f *fakeBackend) Write(p []byte) (int, error) { return len(p), nil }
func (f *fakeBackend) Resize(int, int) error       { return nil }
func (f *fakeBackend) Wait() error                 { <-f.done; return nil }
func (f *fakeBackend) Close() error {
	if f.closes.Add(1) == 1 {
		f.w.Close()
		close(f.done)
	}
	return nil
}

type exitRecorder struct{ exited chan string }

func (e *exitRecorder) Emit(name string, data ...any) {
	if len(name) > 10 && name[:10] == "term:exit:" {
		e.exited <- name
	}
}

func TestCloseKindClosesBackendOnce(t *testing.T) {
	rec := &exitRecorder{exited: make(chan string, 4)}
	var _ events.Emitter = rec
	m := NewManager(rec)
	fb := newFake()
	info := m.Attach("local", "sh", "local", fb)

	m.CloseKind("local")
	_ = m.Close(info.ID) // may race with the pump; must still not double close

	select {
	case <-rec.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("session did not exit")
	}
	if n := fb.closes.Load(); n != 1 {
		t.Fatalf("backend closed %d times, want 1", n)
	}
	if len(m.List()) != 0 {
		t.Fatal("session still listed after exit")
	}
}

type rawFake struct {
	*fakeBackend
	text, raw []byte
}

func (f *rawFake) Write(p []byte) (int, error) { f.text = append(f.text, p...); return len(p), nil }
func (f *rawFake) WriteRaw(p []byte, n int) (int, error) {
	f.raw = append(f.raw, p...)
	return n, nil
}

func TestWriteBytesUsesRawWriter(t *testing.T) {
	m := NewManager(events.Nop{})
	be := &rawFake{fakeBackend: newFake()}
	info := m.Attach("serial", "x", "serial:x", be)
	defer m.Close(info.ID)
	if err := m.WriteBytes(info.ID, []byte{0xAA, '\r', 0xFF}); err != nil {
		t.Fatal(err)
	}
	if string(be.raw) != "\xaa\r\xff" || len(be.text) != 0 {
		t.Errorf("raw=%q text=%q: bytes must bypass Write's translation", be.raw, be.text)
	}
}
