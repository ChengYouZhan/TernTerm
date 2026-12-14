// Package terminal manages terminal sessions and streams their output to the
// UI. A session is anything with a byte stream: a local PTY today, SSH
// channels / serial ports / adb shell later (see Backend).
package terminal

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ternterm/internal/events"
)

// Backend is one live connection behind a terminal tab.
type Backend interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	// Wait blocks until the backend ends (process exit, disconnect).
	Wait() error
}

type Info struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	// Machine names what the session is connected to, for per-machine
	// command history: "user@host:port", "adb:<serial>",
	// "serial:<USB serial number or port>", or "local".
	Machine string `json:"machine"`
}

// Events sent to the UI:
//
//	term:data:<id>  base64-encoded output bytes
//	term:exit:<id>  string reason ("" on clean exit)
type tapEntry struct {
	onOutput func(info Info, data []byte)
	onExit   func(sessionID string)
}

type Manager struct {
	emit         events.Emitter
	mu           sync.Mutex
	sessions     map[string]*session
	nextID       atomic.Uint64
	nextTapID    uint64
	taps         map[uint64]tapEntry
	nextAttachID uint64
	attachHooks  map[uint64]func(info Info)
}

// AddTap registers an additional subscriber for terminal output and exit events,
// returning a function that unsubscribes it.
func (m *Manager) AddTap(onOutput func(info Info, data []byte), onExit func(sessionID string)) func() {
	m.mu.Lock()
	if m.taps == nil {
		m.taps = map[uint64]tapEntry{}
	}
	m.nextTapID++
	id := m.nextTapID
	m.taps[id] = tapEntry{onOutput: onOutput, onExit: onExit}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.taps, id)
		m.mu.Unlock()
	}
}

// SessionSnapshot extends Info with live state and cursor diagnostics for MCP.
type SessionSnapshot struct {
	Info
	State        string `json:"state"`
	Cols         int    `json:"cols"`
	Rows         int    `json:"rows"`
	Cursor       uint64 `json:"cursor"`
	LastOutputAt int64  `json:"lastOutputAt,omitempty"`
	LastInputAt  int64  `json:"lastInputAt,omitempty"`
	IdleMs       int64  `json:"idleMs"`
	AltScreen    bool   `json:"altScreen"`
	CurrentLine  string `json:"currentLine"`
	PromptHint   string `json:"promptHint"`
}

var (
	passwordPromptRe = regexp.MustCompile(`(?i)(password|passphrase).*:\s*$`)
	pagerPromptRe    = regexp.MustCompile(`--More--|^\(END\)|^:\s*$`)
)

func computePromptHint(altScreen bool, idleMs int64, currentLine string) string {
	if altScreen {
		return "alt_screen"
	}
	if passwordPromptRe.MatchString(currentLine) {
		return "password_prompt"
	}
	if pagerPromptRe.MatchString(currentLine) {
		return "pager"
	}
	if idleMs < 500 {
		return "busy"
	}
	return "idle"
}

type session struct {
	info         Info
	be           *onceCloser
	buf          *vtBuffer
	closedCh     chan struct{}
	cols         atomic.Int32
	rows         atomic.Int32
	lastOutputAt atomic.Int64 // UnixMilli
	lastInputAt  atomic.Int64 // UnixMilli
}

var ErrNoSession = errors.New("terminal: no such session")

func NewManager(emit events.Emitter) *Manager {
	return &Manager{emit: emit, sessions: map[string]*session{}}
}

// onceCloser makes Close idempotent. Several paths close a session (tab
// closed, module disabled, backend exited) and some backends crash the
// process on a second Close (go-pty's ConPTY double-frees its handle).
type onceCloser struct {
	Backend
	once   sync.Once
	err    error
	closed atomic.Bool // Close was called by us (not the remote end exiting)
}

func (o *onceCloser) Close() error {
	o.once.Do(func() {
		o.closed.Store(true)
		o.err = o.Backend.Close()
	})
	return o.err
}

// Attach registers a started backend and begins streaming its output.
func (m *Manager) Attach(kind, title, machine string, be Backend) Info {
	id := fmt.Sprintf("t%d", m.nextID.Add(1))
	s := &session{
		info:     Info{ID: id, Title: title, Kind: kind, Machine: machine},
		be:       &onceCloser{Backend: be},
		buf:      newVTBuffer(defaultVTMaxLines, defaultVTMaxBytes),
		closedCh: make(chan struct{}),
	}
	now := time.Now().UnixMilli()
	s.lastOutputAt.Store(now)
	s.lastInputAt.Store(now)
	m.mu.Lock()
	m.sessions[id] = s
	var hooks []func(Info)
	for _, fn := range m.attachHooks {
		hooks = append(hooks, fn)
	}
	m.mu.Unlock()
	for _, fn := range hooks {
		fn(s.info)
	}
	go m.pump(s)
	return s.info
}

// OnAttach registers a callback invoked whenever a new terminal session attaches.
// Returns an unsubscribe function.
func (m *Manager) OnAttach(fn func(info Info)) func() {
	m.mu.Lock()
	if m.attachHooks == nil {
		m.attachHooks = map[uint64]func(Info){}
	}
	m.nextAttachID++
	id := m.nextAttachID
	m.attachHooks[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.attachHooks, id)
		m.mu.Unlock()
	}
}

// Get returns the Info for a live session, if it exists.
func (m *Manager) Get(id string) (Info, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return Info{}, false
	}
	return s.info, true
}

func (m *Manager) pump(s *session) {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.be.Read(buf)
		if n > 0 {
			s.buf.Write(buf[:n])
			s.lastOutputAt.Store(time.Now().UnixMilli())
			m.emit.Emit("term:data:"+s.info.ID, base64.StdEncoding.EncodeToString(buf[:n]))
			m.mu.Lock()
			var extra []func(Info, []byte)
			for _, t := range m.taps {
				if t.onOutput != nil {
					extra = append(extra, t.onOutput)
				}
			}
			m.mu.Unlock()
			if len(extra) > 0 {
				cp := make([]byte, n)
				copy(cp, buf[:n])
				for _, fn := range extra {
					fn(s.info, cp)
				}
			}
		}
		if err != nil {
			break
		}
	}
	reason := ""
	if err := s.be.Wait(); s.be.closed.Load() {
		// We killed it (tab closed / module disabled): the exit code is noise.
		reason = "closed"
	} else if err != nil {
		reason = err.Error()
	}
	m.mu.Lock()
	delete(m.sessions, s.info.ID)
	var extraExit []func(string)
	for _, t := range m.taps {
		if t.onExit != nil {
			extraExit = append(extraExit, t.onExit)
		}
	}
	m.mu.Unlock()
	_ = s.be.Close()
	if s.closedCh != nil {
		close(s.closedCh)
	}
	for _, fn := range extraExit {
		fn(s.info.ID)
	}
	m.emit.Emit("term:exit:"+s.info.ID, reason)
}

func (m *Manager) get(id string) (*session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return nil, ErrNoSession
	}
	return s, nil
}

func (m *Manager) Write(id, data string) error {
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.lastInputAt.Store(time.Now().UnixMilli())
	_, err = io.WriteString(s.be, data)
	return err
}

// WriteOptions controls newline normalization and chunk pacing for WritePaced.
type WriteOptions struct {
	NormalizeNewlines bool
	ChunkSize         int
	ChunkDelay        time.Duration
	LineDelay         time.Duration
}

// DefaultWriteOptions returns safe defaults for multi-line PTY input.
func DefaultWriteOptions() WriteOptions {
	return WriteOptions{
		NormalizeNewlines: true,
		ChunkSize:         256,
		ChunkDelay:        15 * time.Millisecond,
		LineDelay:         25 * time.Millisecond,
	}
}

// WritePaced writes data to session id with optional CRLF/LF -> CR normalization
// and chunked pacing so large multi-line scripts or heredocs do not overflow
// remote PTY input queues or drop trailing commands.
func (m *Manager) WritePaced(ctx context.Context, id, data string, opts WriteOptions) error {
	s, err := m.get(id)
	if err != nil {
		return err
	}
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = 256
	}
	if opts.NormalizeNewlines {
		data = strings.ReplaceAll(data, "\r\n", "\r")
		data = strings.ReplaceAll(data, "\n", "\r")
	}
	if data == "" {
		return nil
	}

	// Fast path: short single-line input (at most a trailing '\r') writes immediately.
	s.lastInputAt.Store(time.Now().UnixMilli())
	crCount := strings.Count(data, "\r")
	if len(data) <= opts.ChunkSize && (crCount == 0 || (crCount == 1 && strings.HasSuffix(data, "\r"))) {
		_, err = io.WriteString(s.be, data)
		return err
	}

	for len(data) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := len(data)
		if n > opts.ChunkSize {
			n = opts.ChunkSize
		}
		if idx := strings.IndexByte(data[:n], '\r'); idx >= 0 {
			n = idx + 1
		}
		chunk := data[:n]
		data = data[n:]

		if _, err := io.WriteString(s.be, chunk); err != nil {
			return err
		}
		if len(data) > 0 {
			delay := opts.ChunkDelay
			if strings.HasSuffix(chunk, "\r") {
				delay = opts.LineDelay
			}
			if delay > 0 {
				t := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					t.Stop()
					return ctx.Err()
				case <-t.C:
				}
			}
		}
	}
	return nil
}

// RawWriter is implemented by backends that translate keyboard input (the
// serial Enter -> CRLF setting) and can also send bytes untouched.
type RawWriter interface {
	WriteRaw(data []byte, n int) (int, error)
}

// WriteBytes sends binary data (e.g. hex typed by the user) without any
// input translation. Write takes a string from JS, which would UTF-8 encode
// bytes above 0x7F; this path keeps them as single bytes.
func (m *Manager) WriteBytes(id string, data []byte) error {
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.lastInputAt.Store(time.Now().UnixMilli())
	if rw, ok := s.be.Backend.(RawWriter); ok {
		_, err = rw.WriteRaw(data, len(data))
	} else {
		_, err = s.be.Write(data)
	}
	return err
}

func (m *Manager) Resize(id string, cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	s, err := m.get(id)
	if err != nil {
		return err
	}
	s.cols.Store(int32(cols))
	s.rows.Store(int32(rows))
	return s.be.Resize(cols, rows)
}

func (m *Manager) Close(id string) error {
	s, err := m.get(id)
	if err != nil {
		return err
	}
	return s.be.Close()
}

// CloseKind closes every session of one kind (used when a module is disabled).
func (m *Manager) CloseKind(kind string) {
	m.mu.Lock()
	var list []*session
	for _, s := range m.sessions {
		if s.info.Kind == kind {
			list = append(list, s)
		}
	}
	m.mu.Unlock()
	for _, s := range list {
		_ = s.be.Close()
	}
}

func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Info, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s.info)
	}
	return out
}

// ListDetailed returns enriched session snapshots for MCP list_sessions.
func (m *Manager) ListDetailed() []SessionSnapshot {
	m.mu.Lock()
	list := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()

	now := time.Now().UnixMilli()
	out := make([]SessionSnapshot, 0, len(list))
	for _, s := range list {
		lastOut := s.lastOutputAt.Load()
		lastIn := s.lastInputAt.Load()
		lastAct := lastOut
		if lastIn > lastAct {
			lastAct = lastIn
		}
		idleMs := now - lastAct
		if idleMs < 0 {
			idleMs = 0
		}
		alt := false
		curLine := ""
		var cur uint64
		if s.buf != nil {
			alt = s.buf.AltScreen()
			curLine = s.buf.CurrentLine()
			if len(curLine) > 512 {
				curLine = curLine[:512]
			}
			cur = s.buf.Cursor()
		}
		out = append(out, SessionSnapshot{
			Info:         s.info,
			State:        "connected",
			Cols:         int(s.cols.Load()),
			Rows:         int(s.rows.Load()),
			Cursor:       cur,
			LastOutputAt: lastOut / 1000,
			LastInputAt:  lastIn / 1000,
			IdleMs:       idleMs,
			AltScreen:    alt,
			CurrentLine:  curLine,
			PromptHint:   computePromptHint(alt, idleMs, curLine),
		})
	}
	return out
}
