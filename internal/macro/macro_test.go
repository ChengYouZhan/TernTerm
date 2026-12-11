package macro

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ternterm/internal/terminal"
)

type fakeBackend struct {
	pr      *io.PipeReader
	pw      *io.PipeWriter
	mu      sync.Mutex
	written bytes.Buffer
	done    chan struct{}
}

func newFakeBackend() *fakeBackend {
	pr, pw := io.Pipe()
	return &fakeBackend{pr: pr, pw: pw, done: make(chan struct{})}
}

func (f *fakeBackend) Read(p []byte) (int, error) { return f.pr.Read(p) }
func (f *fakeBackend) Write(p []byte) (int, error) {
	f.mu.Lock()
	f.written.Write(p)
	f.mu.Unlock()
	return len(p), nil
}
func (f *fakeBackend) Resize(int, int) error { return nil }
func (f *fakeBackend) Wait() error           { <-f.done; return nil }
func (f *fakeBackend) Close() error {
	_ = f.pw.Close()
	_ = f.pr.Close()
	select {
	case <-f.done:
	default:
		close(f.done)
	}
	return nil
}

type stateWatch struct{ ch chan RunState }

func (w stateWatch) Emit(name string, data ...any) {
	if name == EventState && len(data) > 0 {
		if st, ok := data[0].(RunState); ok {
			w.ch <- st
		}
	}
}

func TestMacroSendDelayWait(t *testing.T) {
	sw := stateWatch{ch: make(chan RunState, 32)}
	terms := terminal.NewManager(sw)
	be := newFakeBackend()
	info := terms.Attach("local", "sh", "local", be)
	defer terms.Close(info.ID)

	m := New(filepath.Join(t.TempDir(), "macros.json"), terms, sw)
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()

	saved, err := m.Save(Macro{
		Name:  "Boot sequence",
		Group: "Embedded",
		Steps: []Step{
			{Kind: "send", Text: "echo hi", Enter: true},
			{Kind: "delay", DelayMs: 30},
			{Kind: "wait", Text: "READY>", TimeoutMs: 3000},
			{Kind: "send", Text: "boot", Enter: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := m.Run(info.ID, saved.ID); err != nil {
		t.Fatal(err)
	}

	// Simulate remote prompt arriving with ANSI color codes.
	go func() {
		time.Sleep(80 * time.Millisecond)
		_, _ = be.pw.Write([]byte("\x1b[32mREADY>\x1b[0m "))
	}()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case st := <-sw.ch:
			if !st.Running {
				if st.Error != "" {
					t.Fatalf("macro failed: %s", st.Error)
				}
				be.mu.Lock()
				got := be.written.String()
				be.mu.Unlock()
				if got != "echo hi\rboot\r" {
					t.Fatalf("written = %q, want %q", got, "echo hi\rboot\r")
				}
				return
			}
		case <-deadline:
			t.Fatal("macro did not finish in time")
		}
	}
}
