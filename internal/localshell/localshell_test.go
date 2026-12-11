package localshell

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ternterm/internal/config"
	"ternterm/internal/terminal"
)

type exitWatch struct{ ch chan string }

func (e exitWatch) Emit(name string, _ ...any) {
	if strings.HasPrefix(name, "term:exit:") {
		e.ch <- name
	}
}

// Regression: disabling the module while a shell is open used to close the
// real PTY twice and kill the app.
func TestStopWithOpenShellDoesNotCrash(t *testing.T) {
	store, err := config.OpenPath(filepath.Join(t.TempDir(), "c.json"))
	if err != nil {
		t.Fatal(err)
	}
	ew := exitWatch{ch: make(chan string, 2)}
	terms := terminal.NewManager(ew)
	m := New(terms, store, ew)
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Open(80, 24); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ew.ch:
	case <-time.After(10 * time.Second):
		t.Fatal("shell did not exit after Stop")
	}
	if _, err := m.Open(80, 24); err == nil {
		t.Fatal("Open should fail while the module is disabled")
	}
}
