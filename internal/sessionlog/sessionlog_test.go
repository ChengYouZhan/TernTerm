package sessionlog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ternterm/internal/terminal"
)

type noopEmit struct{}

func (noopEmit) Emit(string, ...any) {}

func TestSessionLogStripANSIAndTimestamps(t *testing.T) {
	m := New(nil, noopEmit{})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()

	logPath := filepath.Join(t.TempDir(), "term.log")
	st, err := m.StartRecording("t1", Options{Path: logPath, StripANSI: true, Timestamps: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.SessionID != "t1" || st.Path != logPath {
		t.Fatalf("unexpected status: %+v", st)
	}

	m.onOutput(terminal.Info{ID: "t1"}, []byte("\x1b[32mhello\x1b[0m "))
	m.onOutput(terminal.Info{ID: "t1"}, []byte("world\r\n\x1b]0;title\x07second line\n"))
	m.onOutput(terminal.Info{ID: "other"}, []byte("ignored\n"))

	if err := m.StopRecording("t1"); err != nil {
		t.Fatal(err)
	}
	if len(m.List()) != 0 {
		t.Fatalf("expected 0 active recordings, got %d", len(m.List()))
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines: %q", len(lines), string(raw))
	}
	if !strings.HasSuffix(lines[0], "] hello world") {
		t.Errorf("line 0 = %q, want suffix '] hello world'", lines[0])
	}
	if !strings.HasSuffix(lines[1], "] second line") {
		t.Errorf("line 1 = %q, want suffix '] second line'", lines[1])
	}
}

func TestSessionLogStopClosesAll(t *testing.T) {
	m := New(nil, noopEmit{})
	_ = m.Start(context.Background())
	logPath := filepath.Join(t.TempDir(), "raw.log")
	if _, err := m.StartRecording("t1", Options{Path: logPath}); err != nil {
		t.Fatal(err)
	}
	m.onOutput(terminal.Info{ID: "t1"}, []byte("\x1b[31mraw\x1b[0m"))
	_ = m.Stop()

	if _, err := m.StartRecording("t1", Options{Path: logPath}); err == nil {
		t.Fatal("expected StartRecording to fail when disabled")
	}
	raw, err := os.ReadFile(logPath)
	if err != nil || string(raw) != "\x1b[31mraw\x1b[0m" {
		t.Fatalf("raw log = %q, err=%v", string(raw), err)
	}
}
