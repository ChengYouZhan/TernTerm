// Package scripts implements Ternterm's unified programmatic script automation
// engine (see docs/scripts-rfc.md). Each running script gets an ephemeral
// loopback HTTP/NDJSON RPC server (or optional stdio pipe) bound to a terminal
// session, with automatic rebind on reconnect and clean process-tree teardown.
package scripts

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ternterm/internal/events"
	"ternterm/internal/terminal"
)

const (
	ModeRPC   = "rpc"
	ModeStdio = "stdio"

	maxLogLines = 400
	maxHistory  = 30
)

// ScriptFile describes one runnable script in the user's scripts directory.
type ScriptFile struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Ext     string `json:"ext"`
	ModTime int64  `json:"modTime"`
}

// RunStatus is the live or historical snapshot of one script execution.
type RunStatus struct {
	ID        string   `json:"id"`
	Script    string   `json:"script"`
	SessionID string   `json:"sessionId"`
	Machine   string   `json:"machine"`
	Mode      string   `json:"mode"` // "rpc" | "stdio"
	State     string   `json:"state"` // "running" | "disconnected" | "done" | "error" | "stopped"
	Started   int64    `json:"started"`
	Finished  int64    `json:"finished,omitempty"`
	Error     string   `json:"error,omitempty"`
	Logs      []string `json:"logs"`
}

// NotifyEvent is emitted on "scripts:notify".
type NotifyEvent struct {
	RunID     string `json:"runId"`
	Script    string `json:"script"`
	SessionID string `json:"sessionId"`
	Message   string `json:"message"`
}

// helperName is the Python helper module written to the scripts folder.
const helperName = "ternterm.py"

// HighlightEvent is emitted on "scripts:highlight".
type HighlightEvent struct {
	RunID     string `json:"runId"`
	SessionID string `json:"sessionId"`
	Color     string `json:"color"`
	Line      string `json:"line,omitempty"`
}

type streamEvent struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	Reason    string `json:"reason,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

// Module is the micro-kernel module for programmatic script automation.
type Module struct {
	dir   string
	terms *terminal.Manager
	emit  events.Emitter

	mu      sync.Mutex
	running bool
	runs    map[string]*scriptRun
	order   []string
	nextSeq atomic.Uint64
}

func New(dir string, terms *terminal.Manager, emit events.Emitter) *Module {
	return &Module{
		dir:   dir,
		terms: terms,
		emit:  emit,
		runs:  map[string]*scriptRun{},
	}
}

func (m *Module) ID() string           { return "scripts" }
func (m *Module) Name() string         { return "Scripts" }
func (m *Module) DefaultEnabled() bool { return true }
func (m *Module) Dir() string          { return m.dir }

func (m *Module) Start(ctx context.Context) error {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	// Keep the ternterm.py helper in step with this version. It sits in the
	// user's folder, so what it replaces is kept next to it.
	helperPath := filepath.Join(m.dir, helperName)
	if old, err := os.ReadFile(helperPath); errors.Is(err, os.ErrNotExist) {
		_ = os.WriteFile(helperPath, []byte(terntermPySource), 0o644)
	} else if err == nil && string(old) != terntermPySource {
		if os.WriteFile(helperPath+".bak", old, 0o644) == nil {
			_ = os.WriteFile(helperPath, []byte(terntermPySource), 0o644)
		}
	}
	m.mu.Lock()
	m.running = true
	m.mu.Unlock()
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.running = false
	var active []*scriptRun
	for _, r := range m.runs {
		active = append(active, r)
	}
	m.mu.Unlock()
	for _, r := range active {
		r.stop()
	}
	return nil
}

// List returns all user script files in the scripts directory (excluding helpers).
func (m *Module) List() ([]ScriptFile, error) {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return nil, err
	}
	var out []ScriptFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == helperName || name == helperName+".bak" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, ScriptFile{
			Name:    name,
			Path:    filepath.Join(m.dir, name),
			Ext:     strings.ToLower(filepath.Ext(name)),
			ModTime: info.ModTime().Unix(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// Create creates a new script file in the scripts directory with an optional template.
func (m *Module) Create(name string) (ScriptFile, error) {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." || name == "ternterm.py" {
		return ScriptFile{}, errors.New("scripts: invalid script name")
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return ScriptFile{}, err
	}
	p := filepath.Join(m.dir, name)
	if _, err := os.Stat(p); err == nil {
		return ScriptFile{}, fmt.Errorf("scripts: %q already exists", name)
	}
	content := starterContent(strings.ToLower(filepath.Ext(name)))
	if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
		return ScriptFile{}, err
	}
	info, _ := os.Stat(p)
	var mt int64
	if info != nil {
		mt = info.ModTime().Unix()
	}
	return ScriptFile{Name: name, Path: p, Ext: strings.ToLower(filepath.Ext(name)), ModTime: mt}, nil
}

func starterContent(ext string) string {
	switch ext {
	case ".py":
		return samplePythonScript
	case ".ps1":
		return "# Ternterm PowerShell script\n# Env: $env:TERNTERM_API, $env:TERNTERM_TOKEN, $env:TERNTERM_SESSION\nWrite-Error \"Running on $env:TERNTERM_SESSION\"\n"
	case ".sh":
		return "#!/usr/bin/env bash\n# Env: $TERNTERM_API, $TERNTERM_TOKEN, $TERNTERM_SESSION\necho \"Running on $TERNTERM_SESSION\" >&2\n"
	default:
		return ""
	}
}

// Delete removes a script file from the scripts directory.
func (m *Module) Delete(name string) error {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "ternterm.py" {
		return errors.New("scripts: invalid script name")
	}
	return os.Remove(filepath.Join(m.dir, name))
}

// Runs returns snapshots of active and recent script runs (newest first).
func (m *Module) Runs() []RunStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RunStatus, 0, len(m.order))
	for i := len(m.order) - 1; i >= 0; i-- {
		if r, ok := m.runs[m.order[i]]; ok {
			out = append(out, r.snapshot())
		}
	}
	return out
}

// ClearFinished removes finished/stopped/errored runs from the list.
func (m *Module) ClearFinished() {
	m.mu.Lock()
	var keep []string
	for _, id := range m.order {
		r := m.runs[id]
		if r == nil {
			continue
		}
		st := r.snapshot().State
		if st == "running" || st == "disconnected" {
			keep = append(keep, id)
		} else {
			delete(m.runs, id)
		}
	}
	m.order = keep
	m.mu.Unlock()
	m.emitChanged()
}

func (m *Module) emitChanged() {
	if m.emit != nil {
		m.emit.Emit("scripts:changed", m.Runs())
	}
}

// Run starts scriptName against sessionID in "rpc" (default) or "stdio" mode.
func (m *Module) Run(sessionID, scriptName, mode string) (RunStatus, error) {
	m.mu.Lock()
	enabled := m.running
	m.mu.Unlock()
	if !enabled {
		return RunStatus{}, errors.New("scripts: module is disabled")
	}
	if mode == "" {
		mode = ModeRPC
	}
	if mode != ModeRPC && mode != ModeStdio {
		return RunStatus{}, fmt.Errorf("scripts: unknown mode %q", mode)
	}
	info, ok := m.terms.Get(sessionID)
	if !ok {
		return RunStatus{}, terminal.ErrNoSession
	}

	scriptName = filepath.Base(strings.TrimSpace(scriptName))
	scriptPath := filepath.Join(m.dir, scriptName)
	if _, err := os.Stat(scriptPath); err != nil {
		return RunStatus{}, fmt.Errorf("scripts: %w", err)
	}

	cmd, err := buildCommand(scriptPath)
	if err != nil {
		return RunStatus{}, err
	}
	return m.startRunWithCmd(info, scriptName, mode, cmd)
}

func (m *Module) startRunWithCmd(info terminal.Info, scriptName, mode string, cmd *exec.Cmd) (RunStatus, error) {
	id := fmt.Sprintf("scr%d", m.nextSeq.Add(1))
	token, err := randomToken(24)
	if err != nil {
		return RunStatus{}, err
	}

	r := &scriptRun{
		mod:       m,
		id:        id,
		script:    scriptName,
		sessionID: info.ID,
		machine:   info.Machine,
		mode:      mode,
		state:     "running",
		started:   time.Now().Unix(),
		token:     token,
		cmd:       cmd,
		doneCh:    make(chan struct{}),
		subs:      map[uint64]chan streamEvent{},
		discCh:    make(chan struct{}),
		reconnCh:  make(chan string),
	}

	// Start ephemeral loopback RPC server (even in stdio mode so helper calls still work).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return RunStatus{}, err
	}
	r.ln = ln
	r.apiURL = "http://" + ln.Addr().String()
	r.srv = &http.Server{Handler: r.routes()}
	go func() { _ = r.srv.Serve(ln) }()

	// Subscribe to terminal output, exit, and reconnect (attach with same machine).
	r.unsubTap = m.terms.AddTap(r.onTermOutput, r.onTermExit)
	r.unsubAttach = m.terms.OnAttach(r.onTermAttach)

	// Prepare child process environment and pipes.
	configureCmd(cmd)
	cmd.Dir = m.dir
	env := os.Environ()
	env = append(env,
		"TERNTERM_API="+r.apiURL,
		"TERNTERM_TOKEN="+r.token,
		"TERNTERM_SESSION="+info.ID,
		"TERNTERM_MACHINE="+info.Machine,
		"PYTHONUNBUFFERED=1",
	)
	if existing := os.Getenv("PYTHONPATH"); existing != "" {
		env = append(env, "PYTHONPATH="+m.dir+string(os.PathListSeparator)+existing)
	} else {
		env = append(env, "PYTHONPATH="+m.dir)
	}
	cmd.Env = env

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		r.cleanup()
		return RunStatus{}, err
	}

	var stdoutPipe io.ReadCloser
	if mode == ModeStdio {
		stdinPipe, err := cmd.StdinPipe()
		if err != nil {
			r.cleanup()
			return RunStatus{}, err
		}
		r.stdioIn = stdinPipe
		stdoutPipe, err = cmd.StdoutPipe()
		if err != nil {
			r.cleanup()
			return RunStatus{}, err
		}
	} else {
		stdoutPipe, err = cmd.StdoutPipe()
		if err != nil {
			r.cleanup()
			return RunStatus{}, err
		}
	}

	if err := cmd.Start(); err != nil {
		r.cleanup()
		return RunStatus{}, fmt.Errorf("scripts: start %s: %w", scriptName, err)
	}

	m.mu.Lock()
	m.runs[id] = r
	m.order = append(m.order, id)
	if len(m.order) > maxHistory {
		// Evict oldest finished run if over cap.
		for idx, oid := range m.order {
			if or := m.runs[oid]; or != nil {
				st := or.snapshot().State
				if st != "running" && st != "disconnected" {
					delete(m.runs, oid)
					m.order = append(m.order[:idx], m.order[idx+1:]...)
					break
				}
			}
		}
	}
	m.mu.Unlock()
	m.emitChanged()

	// Pump stderr into run logs.
	go r.readLogPipe(stderrPipe, "")
	if mode == ModeStdio {
		// In stdio mode, stdout is forwarded back into the bound terminal.
		go r.forwardStdioOut(stdoutPipe)
	} else {
		// In RPC mode, stdout also lands in the run log so print() is visible.
		go r.readLogPipe(stdoutPipe, "")
	}

	// Wait for process exit in background.
	go r.wait()
	return r.snapshot(), nil
}

// StopRun stops a running script by run ID.
func (m *Module) StopRun(runID string) error {
	m.mu.Lock()
	r := m.runs[runID]
	m.mu.Unlock()
	if r == nil {
		return errors.New("scripts: run not found")
	}
	r.stop()
	return nil
}

// --- scriptRun ---

type scriptRun struct {
	mod       *Module
	id        string
	script    string
	mode      string
	started   int64
	token     string
	apiURL    string
	ln        net.Listener
	srv       *http.Server
	cmd       *exec.Cmd
	stdioIn   io.WriteCloser
	doneCh    chan struct{}
	stopOnce  sync.Once

	unsubTap    func()
	unsubAttach func()

	mu           sync.Mutex
	sessionID    string
	machine      string
	disconnected bool
	state        string
	finished     int64
	errMsg       string
	logs         []string
	stopping     bool
	partialLine  strings.Builder

	nextSubID uint64
	subs      map[uint64]chan streamEvent

	discCh   chan struct{}
	reconnCh chan string
}

func (r *scriptRun) snapshot() RunStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	logs := make([]string, len(r.logs))
	copy(logs, r.logs)
	return RunStatus{
		ID:        r.id,
		Script:    r.script,
		SessionID: r.sessionID,
		Machine:   r.machine,
		Mode:      r.mode,
		State:     r.state,
		Started:   r.started,
		Finished:  r.finished,
		Error:     r.errMsg,
		Logs:      logs,
	}
}

func (r *scriptRun) appendLog(line string) {
	r.mu.Lock()
	r.logs = append(r.logs, line)
	if len(r.logs) > maxLogLines {
		r.logs = r.logs[len(r.logs)-maxLogLines:]
	}
	r.mu.Unlock()
	r.mod.emitChanged()
}

func (r *scriptRun) readLogPipe(pipe io.Reader, prefix string) {
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		r.appendLog(prefix + sc.Text())
	}
}

func (r *scriptRun) forwardStdioOut(pipe io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := pipe.Read(buf)
		if n > 0 {
			r.mu.Lock()
			sid := r.sessionID
			disc := r.disconnected
			r.mu.Unlock()
			if !disc && sid != "" {
				_ = r.mod.terms.WriteBytes(sid, buf[:n])
			}
		}
		if err != nil {
			return
		}
	}
}

func (r *scriptRun) broadcast(ev streamEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ch := range r.subs {
		select {
		case ch <- ev:
		default:
			// Slow consumer: drop oldest to keep terminal pump non-blocking.
		}
	}
}

func (r *scriptRun) onTermOutput(info terminal.Info, data []byte) {
	r.mu.Lock()
	if r.disconnected || info.ID != r.sessionID {
		r.mu.Unlock()
		return
	}
	clean := terminal.StripANSI(string(data))
	var lines []string
	for len(clean) > 0 {
		idx := strings.IndexByte(clean, '\n')
		if idx < 0 {
			r.partialLine.WriteString(clean)
			break
		}
		r.partialLine.WriteString(clean[:idx])
		lines = append(lines, r.partialLine.String())
		r.partialLine.Reset()
		clean = clean[idx+1:]
	}
	stdioIn := r.stdioIn
	r.mu.Unlock()

	if len(data) > 0 {
		r.broadcast(streamEvent{Type: "data", Text: string(data)})
	}
	for _, line := range lines {
		r.broadcast(streamEvent{Type: "line", Text: line})
		if stdioIn != nil {
			_, _ = io.WriteString(stdioIn, line+"\n")
		}
	}
}

func (r *scriptRun) onTermExit(sessionID string) {
	r.mu.Lock()
	if r.disconnected || sessionID != r.sessionID {
		r.mu.Unlock()
		return
	}
	r.disconnected = true
	if r.state == "running" {
		r.state = "disconnected"
	}
	close(r.discCh)
	r.discCh = make(chan struct{})
	r.mu.Unlock()

	r.broadcast(streamEvent{Type: "disconnected", Reason: "closed", SessionID: sessionID})
	r.mod.emitChanged()
}

func (r *scriptRun) onTermAttach(info terminal.Info) {
	r.mu.Lock()
	if !r.disconnected || r.machine == "" || info.Machine != r.machine {
		r.mu.Unlock()
		return
	}
	r.sessionID = info.ID
	r.disconnected = false
	if r.state == "disconnected" {
		r.state = "running"
	}
	r.partialLine.Reset()
	ch := r.reconnCh
	r.reconnCh = make(chan string)
	r.mu.Unlock()

	select {
	case ch <- info.ID:
	default:
	}
	close(ch)
	r.broadcast(streamEvent{Type: "reconnected", SessionID: info.ID})
	r.mod.emitChanged()
}

func (r *scriptRun) wait() {
	err := r.cmd.Wait()
	r.mu.Lock()
	wasStopping := r.stopping
	r.finished = time.Now().Unix()
	if wasStopping {
		r.state = "stopped"
	} else if err != nil {
		r.state = "error"
		r.errMsg = err.Error()
	} else {
		r.state = "done"
	}
	r.mu.Unlock()
	r.cleanup()
	close(r.doneCh)
	r.mod.emitChanged()
}

func (r *scriptRun) stop() {
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.stopping = true
		r.mu.Unlock()

		r.broadcast(streamEvent{Type: "stopping"})
		if r.stdioIn != nil {
			_ = r.stdioIn.Close()
		}
		// Give script a brief grace period to handle "stopping" before killing tree.
		select {
		case <-r.doneCh:
			return
		case <-time.After(300 * time.Millisecond):
		}
		killProcessTree(r.cmd)
		select {
		case <-r.doneCh:
		case <-time.After(2 * time.Second):
		}
	})
}

func (r *scriptRun) cleanup() {
	if r.unsubTap != nil {
		r.unsubTap()
	}
	if r.unsubAttach != nil {
		r.unsubAttach()
	}
	if r.stdioIn != nil {
		_ = r.stdioIn.Close()
	}
	if r.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = r.srv.Shutdown(ctx)
		cancel()
	}
	if r.ln != nil {
		_ = r.ln.Close()
	}
}

// --- Local RPC HTTP Handlers ---

func (r *scriptRun) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/send", r.handleSend)
	mux.HandleFunc("/send_hex", r.handleSendHex)
	mux.HandleFunc("/expect", r.handleExpect)
	mux.HandleFunc("/tail", r.handleTail)
	mux.HandleFunc("/notify", r.handleNotify)
	mux.HandleFunc("/highlight", r.handleHighlight)
	mux.HandleFunc("/wait_disconnect", r.handleWaitDisconnect)
	mux.HandleFunc("/wait_reconnect", r.handleWaitReconnect)
	mux.HandleFunc("/stream", r.handleStream)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer "+r.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, req)
	})
}

func (r *scriptRun) currentSession() (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.disconnected {
		return "", false
	}
	return r.sessionID, true
}

func (r *scriptRun) handleSend(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	sid, ok := r.currentSession()
	if !ok {
		http.Error(w, "session disconnected", http.StatusGone)
		return
	}
	if err := r.mod.terms.Write(sid, body.Text); err != nil {
		if errors.Is(err, terminal.ErrNoSession) {
			http.Error(w, "session disconnected", http.StatusGone)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (r *scriptRun) handleSendHex(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Hex string `json:"hex"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cleaned := strings.Map(func(c rune) rune {
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ':' || c == '-' {
			return -1
		}
		return c
	}, body.Hex)
	raw, err := hex.DecodeString(cleaned)
	if err != nil {
		http.Error(w, "invalid hex: "+err.Error(), http.StatusBadRequest)
		return
	}
	sid, ok := r.currentSession()
	if !ok {
		http.Error(w, "session disconnected", http.StatusGone)
		return
	}
	if err := r.mod.terms.WriteBytes(sid, raw); err != nil {
		if errors.Is(err, terminal.ErrNoSession) {
			http.Error(w, "session disconnected", http.StatusGone)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "bytes": len(raw)})
}

func (r *scriptRun) handleExpect(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Pattern   string `json:"pattern"`
		Regex     bool   `json:"regex"`
		TimeoutMs int    `json:"timeout_ms"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	sid, ok := r.currentSession()
	if !ok {
		http.Error(w, "session disconnected", http.StatusGone)
		return
	}
	timeout := time.Duration(body.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	res, err := r.mod.terms.Expect(req.Context(), sid, body.Pattern, body.Regex, timeout)
	if err != nil {
		switch {
		case errors.Is(err, terminal.ErrDisconnected):
			http.Error(w, "session disconnected", http.StatusGone)
		case errors.Is(err, terminal.ErrTimeout):
			http.Error(w, "expect timeout", http.StatusRequestTimeout)
		default:
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
		return
	}
	writeJSON(w, res)
}

func (r *scriptRun) handleTail(w http.ResponseWriter, req *http.Request) {
	n := 50
	if q := req.URL.Query().Get("lines"); q != "" {
		if parsed, err := strconv.Atoi(q); err == nil && parsed > 0 {
			n = parsed
		}
	}
	sid, ok := r.currentSession()
	if !ok {
		http.Error(w, "session disconnected", http.StatusGone)
		return
	}
	lines, err := r.mod.terms.TailLines(sid, n)
	if err != nil {
		http.Error(w, err.Error(), http.StatusGone)
		return
	}
	writeJSON(w, map[string]any{"lines": lines})
}

func (r *scriptRun) handleNotify(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	sid, _ := r.currentSession()
	if r.mod.emit != nil {
		r.mod.emit.Emit("scripts:notify", NotifyEvent{
			RunID:     r.id,
			Script:    r.script,
			SessionID: sid,
			Message:   body.Message,
		})
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (r *scriptRun) handleHighlight(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Color string `json:"color"`
		Line  string `json:"line"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if body.Color == "" {
		body.Color = "#f0b429"
	}
	sid, _ := r.currentSession()
	if r.mod.emit != nil && sid != "" {
		r.mod.emit.Emit("scripts:highlight", HighlightEvent{
			RunID:     r.id,
			SessionID: sid,
			Color:     body.Color,
			Line:      body.Line,
		})
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (r *scriptRun) handleWaitDisconnect(w http.ResponseWriter, req *http.Request) {
	var body struct {
		TimeoutMs int `json:"timeout_ms"`
	}
	_ = json.NewDecoder(req.Body).Decode(&body)
	timeout := time.Duration(body.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	r.mu.Lock()
	if r.disconnected {
		r.mu.Unlock()
		writeJSON(w, map[string]any{"disconnected": true})
		return
	}
	ch := r.discCh
	r.mu.Unlock()

	select {
	case <-ch:
		writeJSON(w, map[string]any{"disconnected": true})
	case <-time.After(timeout):
		http.Error(w, "wait_disconnect timeout", http.StatusRequestTimeout)
	case <-req.Context().Done():
		http.Error(w, "cancelled", http.StatusRequestTimeout)
	}
}

func (r *scriptRun) handleWaitReconnect(w http.ResponseWriter, req *http.Request) {
	var body struct {
		TimeoutMs int `json:"timeout_ms"`
	}
	_ = json.NewDecoder(req.Body).Decode(&body)
	timeout := time.Duration(body.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	r.mu.Lock()
	if !r.disconnected {
		sid := r.sessionID
		r.mu.Unlock()
		writeJSON(w, map[string]any{"reconnected": true, "sessionId": sid})
		return
	}
	ch := r.reconnCh
	r.mu.Unlock()

	select {
	case sid := <-ch:
		if sid == "" {
			r.mu.Lock()
			sid = r.sessionID
			r.mu.Unlock()
		}
		writeJSON(w, map[string]any{"reconnected": true, "sessionId": sid})
	case <-time.After(timeout):
		http.Error(w, "wait_reconnect timeout", http.StatusRequestTimeout)
	case <-req.Context().Done():
		http.Error(w, "cancelled", http.StatusRequestTimeout)
	}
}

func (r *scriptRun) handleStream(w http.ResponseWriter, req *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ch := make(chan streamEvent, 128)
	r.mu.Lock()
	r.nextSubID++
	subID := r.nextSubID
	r.subs[subID] = ch
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.subs, subID)
		r.mu.Unlock()
	}()

	enc := json.NewEncoder(w)
	for {
		select {
		case ev := <-ch:
			if err := enc.Encode(ev); err != nil {
				return
			}
			flusher.Flush()
			if ev.Type == "stopping" {
				return
			}
		case <-req.Context().Done():
			return
		case <-r.doneCh:
			return
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func buildCommand(scriptPath string) (*exec.Cmd, error) {
	ext := strings.ToLower(filepath.Ext(scriptPath))
	switch ext {
	case ".py":
		py := findPython()
		if py == "" {
			return nil, errors.New("scripts: python not found on PATH")
		}
		if py == "py" {
			return exec.Command("py", "-3", scriptPath), nil
		}
		return exec.Command(py, scriptPath), nil
	case ".ps1":
		if runtime.GOOS == "windows" {
			return exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", scriptPath), nil
		}
		return exec.Command("pwsh", "-NoProfile", "-File", scriptPath), nil
	case ".sh":
		return exec.Command("bash", scriptPath), nil
	case ".js", ".mjs":
		return exec.Command("node", scriptPath), nil
	case ".bat", ".cmd":
		return exec.Command("cmd", "/C", scriptPath), nil
	default:
		return exec.Command(scriptPath), nil
	}
}

func findPython() string {
	candidates := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		candidates = []string{"python", "python3", "py"}
	}
	for _, c := range candidates {
		if _, err := exec.LookPath(c); err == nil {
			return c
		}
	}
	return ""
}
