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

func TestExpectSinceEliminatesRaceCondition(t *testing.T) {
	m := NewManager(noopEmit{})
	be, peer := newPipePair()
	defer peer.Close()
	info := m.Attach("ssh", "pi", "pi@pi:22", be)
	defer m.Close(info.ID)

	curBefore, err := m.Cursor(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate fast command finishing BEFORE ExpectSince is called.
	_, _ = io.WriteString(peer, "output line\r\n__DONE__ 0\r\n")
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if c, _ := m.Cursor(info.ID); c > curBefore {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)

	start := time.Now()
	res, err := m.ExpectSince(context.Background(), info.ID, &curBefore, "__DONE__ 0", false, 2*time.Second)
	if err != nil {
		t.Fatalf("ExpectSince should match already-buffered output, got %v", err)
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("ExpectSince took too long: %v", time.Since(start))
	}
	if res.Matched != "__DONE__ 0" || res.Line != "__DONE__ 0" {
		t.Fatalf("unexpected match: %+v", res)
	}
}

func TestReadSinceIncremental(t *testing.T) {
	m := NewManager(noopEmit{})
	be, peer := newPipePair()
	defer peer.Close()
	info := m.Attach("local", "sh", "local", be)
	defer m.Close(info.ID)

	_, _ = io.WriteString(peer, "old1\r\nold2\r\n")
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if tail, _ := m.TailLines(info.ID, 10); len(tail) >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cur, err := m.Cursor(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(peer, "new1\r\nnew2\r\n")
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if c, _ := m.Cursor(info.ID); c > cur {
			res, err := m.ReadSince(info.ID, &cur, 50, 32768)
			if err == nil && len(res.Lines) == 2 && res.Lines[0] == "new1" && res.Lines[1] == "new2" {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	res, _ := m.ReadSince(info.ID, &cur, 50, 32768)
	t.Fatalf("unexpected incremental read: %+v", res)
}
