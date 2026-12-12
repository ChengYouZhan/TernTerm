package terminal

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

type noopEmit struct{}

func (noopEmit) Emit(string, ...any) {}

type pipeBackend struct {
	net.Conn
}

func (p *pipeBackend) Resize(int, int) error { return nil }
func (p *pipeBackend) Wait() error           { return nil }

func newPipePair() (*pipeBackend, net.Conn) {
	a, b := net.Pipe()
	return &pipeBackend{Conn: a}, b
}

func TestTailLinesAndStripANSI(t *testing.T) {
	m := NewManager(noopEmit{})
	be, peer := newPipePair()
	defer peer.Close()

	info := m.Attach("local", "shell", "local", be)
	defer m.Close(info.ID)

	_, _ = io.WriteString(peer, "\x1b[32mbooting...\x1b[0m\r\nready: ok\r\nprompt# ")
	// Wait briefly for pump goroutine to consume.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		lines, err := m.TailLines(info.ID, 10)
		if err == nil && len(lines) == 3 {
			if lines[0] != "booting..." || lines[1] != "ready: ok" || lines[2] != "prompt# " {
				t.Fatalf("unexpected lines: %#v", lines)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	lines, _ := m.TailLines(info.ID, 10)
	t.Fatalf("timed out waiting for lines, got %#v", lines)
}

func TestExpectRegexAndDisconnect(t *testing.T) {
	m := NewManager(noopEmit{})
	be, peer := newPipePair()
	info := m.Attach("serial", "COM3", "serial:COM3", be)

	go func() {
		time.Sleep(30 * time.Millisecond)
		_, _ = io.WriteString(peer, "eth0: \x1b[1minet 192.168.1.42\x1b[0m netmask 255.255.255.0\r\n")
	}()

	res, err := m.Expect(context.Background(), info.ID, `inet (\d+\.\d+\.\d+\.\d+)`, true, 2*time.Second)
	if err != nil {
		t.Fatalf("Expect failed: %v", err)
	}
	if len(res.Groups) < 2 || res.Groups[1] != "192.168.1.42" {
		t.Fatalf("unexpected groups: %+v", res)
	}

	// Closing peer should make Expect return ErrDisconnected.
	go func() {
		time.Sleep(30 * time.Millisecond)
		_ = peer.Close()
	}()
	_, err = m.Expect(context.Background(), info.ID, "never-matches", false, 2*time.Second)
	if !errors.Is(err, ErrDisconnected) {
		t.Fatalf("expected ErrDisconnected, got %v", err)
	}
}
