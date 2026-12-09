package trigger

import (
	"context"
	"io"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ternterm/internal/terminal"
)

type captureEmit struct {
	mu     sync.Mutex
	events []HitEvent
}

func (c *captureEmit) Emit(name string, data ...any) {
	if name != EventHit || len(data) == 0 {
		return
	}
	if h, ok := data[0].(HitEvent); ok {
		c.mu.Lock()
		c.events = append(c.events, h)
		c.mu.Unlock()
	}
}

func (c *captureEmit) hits() []HitEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]HitEvent(nil), c.events...)
}

type pipeBackend struct {
	r    *io.PipeReader
	w    *io.PipeWriter
	inR  *io.PipeReader
	inW  *io.PipeWriter
	done chan struct{}
}

func newPipeBackend() *pipeBackend {
	r, w := io.Pipe()
	inR, inW := io.Pipe()
	return &pipeBackend{r: r, w: w, inR: inR, inW: inW, done: make(chan struct{})}
}

func (b *pipeBackend) Read(p []byte) (int, error)  { return b.r.Read(p) }
func (b *pipeBackend) Write(p []byte) (int, error) { return b.inW.Write(p) }
func (b *pipeBackend) Resize(int, int) error       { return nil }
func (b *pipeBackend) Wait() error                 { <-b.done; return nil }
func (b *pipeBackend) Close() error {
	select {
	case <-b.done:
	default:
		close(b.done)
	}
	_ = b.w.Close()
	_ = b.r.Close()
	_ = b.inW.Close()
	_ = b.inR.Close()
	return nil
}

func TestStripANSIAndUnescape(t *testing.T) {
	if got := stripANSI("\x1b[31mERROR\x1b[0m: fail\r"); got != "ERROR: fail" {
		t.Fatalf("stripANSI got %q", got)
	}
	if got := stripANSI("\x1b]7;file://host/tmp\x07prompt$ "); got != "prompt$ " {
		t.Fatalf("stripANSI OSC got %q", got)
	}
	if got := unescapeSend(`admin\r\x03`); got != "admin\r\x03" {
		t.Fatalf("unescapeSend got %q", got)
	}
}

func TestTriggerSendNotifyCooldownAndOnce(t *testing.T) {
	emit := &captureEmit{}
	terms := terminal.NewManager(emit)
	path := filepath.Join(t.TempDir(), "triggers.json")
	mod := New(path, terms, emit)
	mod.idleFlush = 30 * time.Millisecond
	if err := mod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer mod.Stop()

	// Rule 1: idle-tail prompt auto-send (once per session)
	if _, err := mod.Save(Rule{
		Name:    "auto-login",
		Enabled: true,
		Kinds:   []string{"serial"},
		Pattern: "login:",
		Once:    true,
		Actions: []Action{{Type: "send", Text: `root\r`}},
	}); err != nil {
		t.Fatal(err)
	}

	// Rule 2: regex + ANSI stripped notify & highlight with cooldown
	if _, err := mod.Save(Rule{
		Name:       "panic",
		Enabled:    true,
		Pattern:    `Kernel panic - (.+)`,
		IsRegex:    true,
		CooldownMs: 500,
		Actions: []Action{
			{Type: "notify"},
			{Type: "highlight", Color: "#f85149"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	be := newPipeBackend()
	info := terms.Attach("serial", "COM3", "serial:COM3", be)
	defer terms.Close(info.ID)

	// Read what trigger writes back to stdin
	gotSend := make(chan string, 2)
	go func() {
		buf := make([]byte, 64)
		for {
			n, err := be.inR.Read(buf)
			if n > 0 {
				gotSend <- string(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	// Write prompt WITHOUT newline -> idle flush should trigger send "root\r"
	_, _ = io.WriteString(be.w, "board login: ")
	select {
	case s := <-gotSend:
		if s != "root\r" {
			t.Fatalf("expected root\\r, got %q", s)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for idle-tail trigger send")
	}

	// Second "login:" should NOT fire because Once=true
	_, _ = io.WriteString(be.w, "\nboard login: ")
	select {
	case s := <-gotSend:
		t.Fatalf("unexpected second send on Once rule: %q", s)
	case <-time.After(120 * time.Millisecond):
	}

	// Write ANSI-colored panic twice rapidly -> cooldown should allow only 1 fire (2 actions: notify + highlight)
	_, _ = io.WriteString(be.w, "\x1b[31mKernel panic - not syncing\x1b[0m\n")
	_, _ = io.WriteString(be.w, "\x1b[31mKernel panic - duplicate\x1b[0m\n")
	time.Sleep(80 * time.Millisecond)

	var notifyCount, hiCount int
	for _, h := range emit.hits() {
		switch h.Action {
		case "notify":
			notifyCount++
		case "highlight":
			hiCount++
		}
	}
	if notifyCount != 1 || hiCount != 1 {
		t.Fatalf("expected 1 notify & 1 highlight (cooldown), got notify=%d highlight=%d", notifyCount, hiCount)
	}

	// Reload from disk verifies persistence
	mod2 := New(path, nil, nil)
	if err := mod2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mod2.List()) != 2 {
		t.Fatalf("expected 2 persisted rules, got %d", len(mod2.List()))
	}
}
