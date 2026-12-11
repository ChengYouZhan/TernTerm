// Package sessionlog is the "sessionlog" module: live recording of terminal
// output streams to local .log files with optional ANSI stripping and
// per-line timestamps.
package sessionlog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"ternterm/internal/events"
	"ternterm/internal/terminal"
)

const EventChanged = "sessionlog:changed"

type Options struct {
	Path       string `json:"path"`
	StripANSI  bool   `json:"stripAnsi"`
	Timestamps bool   `json:"timestamps"`
}

type Status struct {
	SessionID  string `json:"sessionId"`
	Path       string `json:"path"`
	StripANSI  bool   `json:"stripAnsi"`
	Timestamps bool   `json:"timestamps"`
	Bytes      int64  `json:"bytes"`
	StartedAt  int64  `json:"startedAt"`
}

type recorder struct {
	sessionID   string
	path        string
	stripANSI   bool
	timestamps  bool
	startedAt   int64
	bytes       int64
	atLineStart bool
	file        *os.File
}

type Module struct {
	terms *terminal.Manager
	emit  events.Emitter

	mu    sync.Mutex
	on    bool
	unsub func()
	recs  map[string]*recorder
}

func New(terms *terminal.Manager, emit events.Emitter) *Module {
	return &Module{
		terms: terms,
		emit:  emit,
		recs:  map[string]*recorder{},
	}
}

func (*Module) ID() string           { return "sessionlog" }
func (*Module) Name() string         { return "Session Logging" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(context.Context) error {
	m.mu.Lock()
	m.on = true
	if m.terms != nil && m.unsub == nil {
		m.unsub = m.terms.AddTap(m.onOutput, m.onExit)
	}
	m.mu.Unlock()
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.on = false
	if m.unsub != nil {
		m.unsub()
		m.unsub = nil
	}
	recs := m.recs
	m.recs = map[string]*recorder{}
	m.mu.Unlock()

	for _, r := range recs {
		_ = r.file.Close()
	}
	m.broadcast()
	return nil
}

// StartRecording begins writing sessionID's terminal output to opts.Path.
func (m *Module) StartRecording(sessionID string, opts Options) (Status, error) {
	m.mu.Lock()
	on := m.on
	m.mu.Unlock()
	if !on {
		return Status{}, errors.New("Session Logging module is disabled")
	}
	if strings.TrimSpace(sessionID) == "" {
		return Status{}, errors.New("session ID is required")
	}
	if strings.TrimSpace(opts.Path) == "" {
		return Status{}, errors.New("log file path is required")
	}
	if err := os.MkdirAll(filepath.Dir(opts.Path), 0o755); err != nil {
		return Status{}, err
	}
	f, err := os.OpenFile(opts.Path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return Status{}, err
	}

	rec := &recorder{
		sessionID:   sessionID,
		path:        opts.Path,
		stripANSI:   opts.StripANSI,
		timestamps:  opts.Timestamps,
		startedAt:   time.Now().Unix(),
		atLineStart: true,
		file:        f,
	}

	m.mu.Lock()
	if old, ok := m.recs[sessionID]; ok {
		_ = old.file.Close()
	}
	m.recs[sessionID] = rec
	st := rec.status()
	m.mu.Unlock()

	m.broadcast()
	return st, nil
}

// StopRecording closes the active log file for sessionID.
func (m *Module) StopRecording(sessionID string) error {
	m.mu.Lock()
	rec, ok := m.recs[sessionID]
	if ok {
		delete(m.recs, sessionID)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	err := rec.file.Close()
	m.broadcast()
	return err
}

func (m *Module) List() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.recs))
	for _, r := range m.recs {
		out = append(out, r.status())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt < out[j].StartedAt })
	return out
}

func (r *recorder) status() Status {
	return Status{
		SessionID:  r.sessionID,
		Path:       r.path,
		StripANSI:  r.stripANSI,
		Timestamps: r.timestamps,
		Bytes:      r.bytes,
		StartedAt:  r.startedAt,
	}
}

func (m *Module) broadcast() {
	if m.emit != nil {
		m.emit.Emit(EventChanged, m.List())
	}
}

func (m *Module) onOutput(info terminal.Info, data []byte) {
	m.mu.Lock()
	rec := m.recs[info.ID]
	if rec == nil {
		m.mu.Unlock()
		return
	}
	payload := formatChunk(data, rec.stripANSI, rec.timestamps, &rec.atLineStart, time.Now())
	if len(payload) > 0 {
		n, _ := rec.file.Write(payload)
		rec.bytes += int64(n)
	}
	m.mu.Unlock()
}

func (m *Module) onExit(sessionID string) {
	_ = m.StopRecording(sessionID)
}

var ansiRe = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])`)

// StripANSI removes common ANSI CSI, OSC, and 2-byte escape sequences.
func StripANSI(s string) string {
	return ansiRe.ReplaceAllString(s, "")
}

func formatChunk(data []byte, stripANSI, timestamps bool, atLineStart *bool, now time.Time) []byte {
	if !stripANSI && !timestamps {
		return data
	}
	s := string(data)
	if stripANSI {
		s = StripANSI(s)
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "")
	}
	if !timestamps {
		return []byte(s)
	}
	stamp := now.Format("[2006-01-02 15:04:05.000] ")
	var b strings.Builder
	b.Grow(len(s) + 32)
	for i := 0; i < len(s); i++ {
		if *atLineStart {
			b.WriteString(stamp)
			*atLineStart = false
		}
		ch := s[i]
		b.WriteByte(ch)
		if ch == '\n' {
			*atLineStart = true
		}
	}
	return []byte(b.String())
}
