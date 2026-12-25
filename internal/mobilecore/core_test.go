package mobilecore

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"ternterm/internal/history"
	"ternterm/internal/sshterm"
	"ternterm/internal/terminal"
	"ternterm/internal/testsshd"
)

type fakeHost struct {
	mu     sync.Mutex
	events []string
	active int
}

func (h *fakeHost) Emit(name, payload string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, name+" "+payload)
}
func (h *fakeHost) OpenURL(string) error { return nil }
func (h *fakeHost) SetActive(n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.active = n
}
func (h *fakeHost) Seal(b []byte) ([]byte, error) { return append([]byte("sealed:"), b...), nil }
func (h *fakeHost) Open(b []byte) ([]byte, error) { return b[len("sealed:"):], nil }
func (h *fakeHost) getActive() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.active
}

func newCore(t *testing.T) (*Core, *fakeHost) {
	t.Helper()
	h := &fakeHost{}
	c, err := New(t.TempDir(), h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c, h
}

func call[T any](t *testing.T, c *Core, method string, args ...any) T {
	t.Helper()
	if args == nil {
		args = []any{}
	}
	in, _ := json.Marshal(args)
	var r struct {
		Result T      `json:"result"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal([]byte(c.Call(method, string(in))), &r); err != nil {
		t.Fatal(err)
	}
	if r.Error != "" {
		t.Fatalf("%s: %s", method, r.Error)
	}
	return r.Result
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSessionLifeCycle(t *testing.T) {
	srv, err := testsshd.Start(testsshd.Config{User: "u", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	c, h := newCore(t)

	o := sshterm.Options{Host: "127.0.0.1", Port: srv.Port(), User: "u", Password: "pw", Cols: 80, Rows: 24}
	r := call[sshterm.ConnectResult](t, c, "Connect", o)
	if r.HostKey == nil || r.HostKey.Fingerprint != ssh.FingerprintSHA256(srv.HostKey) {
		t.Fatalf("host key prompt = %+v", r)
	}
	if n := h.getActive(); n != 0 {
		t.Errorf("active = %d while only asking about the host key", n)
	}
	o.AcceptHostKey = r.HostKey.Fingerprint
	id := call[sshterm.ConnectResult](t, c, "Connect", o).Session.ID
	if n := h.getActive(); n != 1 {
		t.Errorf("active = %d with one session", n)
	}

	call[none](t, c, "Resize", id, size{100, 30})
	call[none](t, c, "Write", id, "hi")
	replayed := func() (string, int64) {
		out := call[Output](t, c, "Replay", id)
		b, _ := base64.StdEncoding.DecodeString(out.Data)
		return string(b), out.End
	}
	waitFor(t, "the echo", func() bool { s, _ := replayed(); return strings.Contains(s, "echo:hi") })
	if s, end := replayed(); int64(len(s)) != end {
		t.Errorf("replay has %d bytes but ends at %d", len(s), end)
	}

	// An ended session stays listed until its tab is closed.
	if err := c.terms.Close(id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the session to end", func() bool { return h.getActive() == 0 })
	if l := call[[]Session](t, c, "Sessions"); len(l) != 1 || !l[0].Exited {
		t.Fatalf("sessions = %+v", l)
	}
	call[none](t, c, "CloseSession", id)
	if l := call[[]Session](t, c, "Sessions"); len(l) != 0 {
		t.Errorf("sessions after close = %+v", l)
	}
}

const desktopBackup = `{"schemaVersion":1,"appVersion":"1.5.0","sshProfiles":[
 {"id":"a","name":"pi","host":"pi.example.com","port":22,"user":"pi","auth":"password","proxyCommand":"cloudflared access ssh --hostname %h","hasPassword":true},
 {"id":"b","name":"vm","host":"10.0.0.2","port":22,"user":"root","auth":"key","keyPath":"C:\\Users\\me\\.ssh\\id_ed25519"}],
 "historyFavorites":{"pi@pi.example.com:22":["uptime","df -h"]},"ui":{"fontSize":20,"theme":"light"}}`

func TestImportDesktopBackup(t *testing.T) {
	c, _ := newCore(t)
	sum := call[ImportSummary](t, c, "ImportBackup", desktopBackup)
	if sum.SSHCount != 2 || sum.FavoriteCount != 2 || sum.NeedKey != 1 {
		t.Errorf("summary = %+v", sum)
	}
	ps := c.store.SSHProfiles()
	if len(ps) != 2 || ps[0].HasPassword || ps[1].KeyPath != "" {
		t.Fatalf("profiles = %+v", ps)
	}
	if ui := c.store.UI(); ui.FontSize == 20 || ui.Theme == "light" {
		t.Errorf("the desktop's appearance replaced this device's: %+v", ui)
	}
	if got := commands(t, c, "pi@pi.example.com:22"); got != "*uptime *df -h" {
		t.Errorf("favorites = %v", got)
	}

	// Importing again must not lose the key added on the phone.
	p := ps[1]
	p.KeyPath = sshterm.StoredKeyPrefix + "sshkey:1"
	call[any](t, c, "SaveProfile", saveRequest{Profile: p})
	if sum := call[ImportSummary](t, c, "ImportBackup", desktopBackup); sum.NeedKey != 0 {
		t.Errorf("second import: %+v", sum)
	}
	if got := c.store.SSHProfiles()[1].KeyPath; got != p.KeyPath {
		t.Errorf("key path = %q", got)
	}
}

// commands lists a machine's history; favorites are marked with a star.
func commands(t *testing.T, c *Core, machine string) string {
	t.Helper()
	var out []string
	for _, e := range call[[]history.Entry](t, c, "History", machine) {
		if e.Fav != 0 {
			e.Cmd = "*" + e.Cmd
		}
		out = append(out, e.Cmd)
	}
	return strings.Join(out, " ")
}

func TestHistory(t *testing.T) {
	c, _ := newCore(t)
	const m = "u@h:22"
	for _, cmd := range []string{"ls", " secret", "make", "top"} {
		call[none](t, c, "HistoryAdd", m, cmd)
	}
	call[none](t, c, "HistoryPin", m, history.Entry{Cmd: "ls", Fav: 1})
	call[none](t, c, "HistoryDelete", m, "top")
	if got := commands(t, c, m); got != "*ls make" {
		t.Errorf("history = %q", got)
	}
	call[none](t, c, "HistoryClear", m)
	call[none](t, c, "HistoryPin", m, history.Entry{Cmd: "ls"})
	if got := commands(t, c, m); got != "ls" {
		t.Errorf("after clearing and unpinning = %q", got)
	}
}

func TestCallReportsErrors(t *testing.T) {
	c, _ := newCore(t)
	c.handlers["Boom"] = func([]json.RawMessage) (any, error) { panic("x") }
	for _, in := range [][2]string{{"Nope", "[]"}, {"Write", "[]"}, {"Write", "{"}, {"Connect", `["x"]`}, {"Boom", "[]"}, {"ImportBackup", `["{}"]`}} {
		if out := c.Call(in[0], in[1]); !strings.HasPrefix(out, `{"error":`) {
			t.Errorf("Call(%q, %q) = %s", in[0], in[1], out)
		}
	}
}

func TestReplayIsBoundedAndStartsAtALine(t *testing.T) {
	s := newScreens(func(string, string) {}, func(string) {})
	s.add(terminal.Info{ID: "t1"})
	line := strings.Repeat("x", 99) + "\n"
	total := 0
	for total < 3*maxReplay {
		s.Emit("term:data:t1", base64.StdEncoding.EncodeToString([]byte(line)))
		total += len(line)
	}
	out, err := s.replay("t1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := base64.StdEncoding.DecodeString(out.Data)
	if len(b) > maxReplay || len(b)%len(line) != 0 || out.End != int64(total) {
		t.Errorf("replay: %d bytes, end %d of %d", len(b), out.End, total)
	}
}

// Opening the on-screen keyboard resizes the terminal right before the user
// types, so the first key must not get lost between the two.
func TestInputAfterResizeArrivesComplete(t *testing.T) {
	srv, err := testsshd.Start(testsshd.Config{User: "u", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	c, _ := newCore(t)
	o := sshterm.Options{Host: "127.0.0.1", Port: srv.Port(), User: "u", Password: "pw"}
	o.AcceptHostKey = ssh.FingerprintSHA256(srv.HostKey)
	id := call[sshterm.ConnectResult](t, c, "Connect", o).Session.ID
	want := ""
	for i := range 50 {
		call[none](t, c, "Resize", id, size{40 + i%2, 20 + i%2*20})
		for _, k := range []string{"e", "c", "h"} {
			call[none](t, c, "Write", id, k)
			want += k
		}
	}
	waitFor(t, "every key", func() bool {
		b, _ := base64.StdEncoding.DecodeString(call[Output](t, c, "Replay", id).Data)
		return strings.ReplaceAll(string(b), "echo:", "") == want
	})
}

// A server that prints in tiny packets must not cause one message to the
// WebView per packet; nothing may be lost, and the exit still comes last.
func TestSmallOutputIsSentTogether(t *testing.T) {
	var mu sync.Mutex
	var got strings.Builder
	var names []string
	var end int64
	s := newScreens(func(name, payload string) {
		mu.Lock()
		defer mu.Unlock()
		names = append(names, name)
		if name == "term:data:t1" {
			var o Output
			_ = json.Unmarshal([]byte(payload), &o)
			b, _ := base64.StdEncoding.DecodeString(o.Data)
			got.Write(b)
			end = o.End
			if int64(got.Len()) != end {
				t.Errorf("end = %d after %d bytes", end, got.Len())
			}
		}
	}, func(string) {})
	s.add(terminal.Info{ID: "t1"})
	var want strings.Builder
	for i := range 20000 {
		line := fmt.Sprintln(i)
		want.WriteString(line)
		s.Emit("term:data:t1", base64.StdEncoding.EncodeToString([]byte(line)))
	}
	s.Emit("term:exit:t1", "bye")
	mu.Lock()
	defer mu.Unlock()
	if got.String() != want.String() {
		t.Errorf("got %d of %d bytes", got.Len(), want.Len())
	}
	if len(names) > 1000 {
		t.Errorf("%d messages for 20000 packets", len(names))
	}
	if names[len(names)-1] != "term:exit:t1" {
		t.Errorf("last event = %s", names[len(names)-1])
	}
}

// Closing a tab must release a session that waits for the UI.
func TestClosingATabReleasesItsOutput(t *testing.T) {
	stuck := make(chan struct{})
	s := newScreens(func(string, string) { <-stuck }, func(string) {})
	s.add(terminal.Info{ID: "t1"})
	done := make(chan struct{})
	go func() {
		defer close(done)
		chunk := base64.StdEncoding.EncodeToString(make([]byte, 32<<10))
		for range 10 {
			s.Emit("term:data:t1", chunk)
		}
	}()
	select {
	case <-done:
		t.Error("output was not held back")
	case <-time.After(50 * time.Millisecond):
	}
	s.remove("t1")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the session is still blocked")
	}
	close(stuck)
}
