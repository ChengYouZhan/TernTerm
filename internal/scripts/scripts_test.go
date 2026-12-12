package scripts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ternterm/internal/terminal"
)

type captureEmit struct {
	mu     sync.Mutex
	events []string
	notify []NotifyEvent
	hl     []HighlightEvent
}

func (c *captureEmit) Emit(name string, data ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, name)
	if name == "scripts:notify" && len(data) > 0 {
		if ev, ok := data[0].(NotifyEvent); ok {
			c.notify = append(c.notify, ev)
		}
	}
	if name == "scripts:highlight" && len(data) > 0 {
		if ev, ok := data[0].(HighlightEvent); ok {
			c.hl = append(c.hl, ev)
		}
	}
}

type pipeBackend struct{ net.Conn }

func (p *pipeBackend) Resize(int, int) error { return nil }
func (p *pipeBackend) Wait() error           { return nil }

func newPipePair() (*pipeBackend, net.Conn) {
	a, b := net.Pipe()
	return &pipeBackend{Conn: a}, b
}

func TestListCreateDeleteAndHelper(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "scripts")
	emit := &captureEmit{}
	terms := terminal.NewManager(emit)
	mod := New(dir, terms, emit)
	if err := mod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer mod.Stop()

	if _, err := os.Stat(filepath.Join(dir, "ternterm.py")); err != nil {
		t.Fatalf("expected ternterm.py helper to be created: %v", err)
	}
	// ternterm.py should not appear in user script listing.
	list, err := mod.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("expected empty user script list, got %+v", list)
	}

	sf, err := mod.Create("reboot_test.py")
	if err != nil {
		t.Fatal(err)
	}
	if sf.Name != "reboot_test.py" || sf.Ext != ".py" {
		t.Fatalf("unexpected created script: %+v", sf)
	}
	list, _ = mod.List()
	if len(list) != 1 || list[0].Name != "reboot_test.py" {
		t.Fatalf("unexpected list: %+v", list)
	}
	if err := mod.Delete("reboot_test.py"); err != nil {
		t.Fatal(err)
	}
	list, _ = mod.List()
	if len(list) != 0 {
		t.Fatalf("expected empty list after delete, got %+v", list)
	}
}

func TestRPCEndpointsAndReconnectRebind(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "scripts")
	emit := &captureEmit{}
	terms := terminal.NewManager(emit)
	mod := New(dir, terms, emit)
	_ = mod.Start(context.Background())
	defer mod.Stop()

	be1, peer1 := newPipePair()
	info1 := terms.Attach("serial", "COM3", "serial:COM3", be1)

	// Create a scriptRun directly with an in-process RPC server (no external python needed).
	r := &scriptRun{
		mod:       mod,
		id:        "scr1",
		script:    "test.py",
		sessionID: info1.ID,
		machine:   info1.Machine,
		mode:      ModeRPC,
		state:     "running",
		started:   time.Now().Unix(),
		token:     "secret-token",
		doneCh:    make(chan struct{}),
		subs:      map[uint64]chan streamEvent{},
		discCh:    make(chan struct{}),
		reconnCh:  make(chan string),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r.ln = ln
	r.apiURL = "http://" + ln.Addr().String()
	r.srv = &http.Server{Handler: r.routes()}
	go func() { _ = r.srv.Serve(ln) }()
	r.unsubTap = terms.AddTap(r.onTermOutput, r.onTermExit)
	r.unsubAttach = terms.OnAttach(r.onTermAttach)
	defer func() {
		close(r.doneCh)
		r.cleanup()
	}()

	post := func(path string, payload any) *http.Response {
		t.Helper()
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", r.apiURL+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+r.token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s failed: %v", path, err)
		}
		return resp
	}

	// 1. Unauthorized request rejected.
	reqNoAuth, _ := http.NewRequest("POST", r.apiURL+"/send", strings.NewReader(`{"text":"x"}`))
	respNoAuth, err := http.DefaultClient.Do(reqNoAuth)
	if err != nil {
		t.Fatal(err)
	}
	respNoAuth.Body.Close()
	if respNoAuth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", respNoAuth.StatusCode)
	}

	// 2. /send and /send_hex write to terminal backend.
	gotCh := make(chan []byte, 2)
	go func() {
		buf := make([]byte, 64)
		n, _ := peer1.Read(buf)
		gotCh <- append([]byte(nil), buf[:n]...)
		n, _ = peer1.Read(buf)
		gotCh <- append([]byte(nil), buf[:n]...)
	}()
	resp := post("/send", map[string]string{"text": "reboot\r"})
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("/send status = %d", resp.StatusCode)
	}
	resp = post("/send_hex", map[string]string{"hex": "AA 55 01"})
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("/send_hex status = %d", resp.StatusCode)
	}
	if string(<-gotCh) != "reboot\r" {
		t.Fatalf("unexpected /send bytes")
	}
	if !bytes.Equal(<-gotCh, []byte{0xAA, 0x55, 0x01}) {
		t.Fatalf("unexpected /send_hex bytes")
	}

	// 3. /notify and /highlight emit Wails events.
	resp = post("/notify", map[string]string{"message": "IP found"})
	resp.Body.Close()
	resp = post("/highlight", map[string]string{"color": "#ff0000"})
	resp.Body.Close()
	emit.mu.Lock()
	if len(emit.notify) != 1 || emit.notify[0].Message != "IP found" {
		t.Fatalf("unexpected notify events: %+v", emit.notify)
	}
	if len(emit.hl) != 1 || emit.hl[0].Color != "#ff0000" {
		t.Fatalf("unexpected highlight events: %+v", emit.hl)
	}
	emit.mu.Unlock()

	// 4. Open /stream and verify line + disconnected + reconnected events.
	streamReq, _ := http.NewRequest("GET", r.apiURL+"/stream", nil)
	streamReq.Header.Set("Authorization", "Bearer "+r.token)
	streamResp, err := http.DefaultClient.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}
	defer streamResp.Body.Close()
	sc := bufio.NewScanner(streamResp.Body)
	nextEv := func() streamEvent {
		t.Helper()
		for sc.Scan() {
			var ev streamEvent
			_ = json.Unmarshal(sc.Bytes(), &ev)
			if ev.Type != "data" {
				return ev
			}
		}
		t.Fatalf("stream ended early")
		return streamEvent{}
	}

	_, _ = io.WriteString(peer1, "boot ok\r\n")
	if ev := nextEv(); ev.Type != "line" || ev.Text != "boot ok" {
		t.Fatalf("expected line event, got %+v", ev)
	}

	// 5. Disconnect triggers 410 Gone on /send and emits disconnected event.
	_ = peer1.Close()
	if ev := nextEv(); ev.Type != "disconnected" {
		t.Fatalf("expected disconnected event, got %+v", ev)
	}
	resp = post("/send", map[string]string{"text": "hi"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone while disconnected, got %d", resp.StatusCode)
	}

	// 6. Reconnect with same machine rebinds automatically!
	be2, peer2 := newPipePair()
	defer peer2.Close()
	info2 := terms.Attach("serial", "COM3", "serial:COM3", be2)
	if ev := nextEv(); ev.Type != "reconnected" || ev.SessionID != info2.ID {
		t.Fatalf("expected reconnected to %s, got %+v", info2.ID, ev)
	}

	got2 := make(chan string, 1)
	go func() {
		buf := make([]byte, 32)
		n, _ := peer2.Read(buf)
		got2 <- string(buf[:n])
	}()
	resp = post("/send", map[string]string{"text": "after-reconnect\r"})
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("/send after reconnect status = %d", resp.StatusCode)
	}
	if s := <-got2; s != "after-reconnect\r" {
		t.Fatalf("expected 'after-reconnect\\r', got %q", s)
	}
}
