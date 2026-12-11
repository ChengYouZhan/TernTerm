// Package macro is the "macro" module: reusable multi-step command sequences
// and snippets (send text, delay, wait for prompt/pattern) runnable on any
// live terminal tab.
package macro

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"ternterm/internal/events"
	"ternterm/internal/sessionlog"
	"ternterm/internal/terminal"
)

const EventState = "macro:state"

type Step struct {
	Kind      string `json:"kind"` // send | delay | wait
	Text      string `json:"text,omitempty"`
	Enter     bool   `json:"enter,omitempty"`
	DelayMs   int    `json:"delayMs,omitempty"`
	Regex     bool   `json:"regex,omitempty"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`
}

type Macro struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group,omitempty"`
	Steps []Step `json:"steps"`
}

type RunState struct {
	SessionID string `json:"sessionId"`
	MacroID   string `json:"macroId"`
	MacroName string `json:"macroName"`
	Step      int    `json:"step"`
	Total     int    `json:"total"`
	Running   bool   `json:"running"`
	Error     string `json:"error,omitempty"`
}

type Module struct {
	path  string
	terms *terminal.Manager
	emit  events.Emitter

	mu      sync.Mutex
	on      bool
	ctx     context.Context
	macros  []Macro
	running map[string]context.CancelFunc // sessionID -> cancel
	nextID  int64
}

func New(path string, terms *terminal.Manager, emit events.Emitter) *Module {
	m := &Module{
		path:    path,
		terms:   terms,
		emit:    emit,
		running: map[string]context.CancelFunc{},
	}
	_ = m.load()
	return m
}

func (*Module) ID() string           { return "macro" }
func (*Module) Name() string         { return "Macros" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx = ctx
	m.on = true
	m.mu.Unlock()
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.on = false
	cancels := m.running
	m.running = map[string]context.CancelFunc{}
	m.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	return nil
}

func (m *Module) load() error {
	raw, err := os.ReadFile(m.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var list []Macro
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	m.mu.Lock()
	m.macros = list
	m.mu.Unlock()
	return nil
}

func (m *Module) saveLocked() error {
	if m.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m.macros, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.path, b, 0o644)
}

func (m *Module) List() []Macro {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Macro, len(m.macros))
	copy(out, m.macros)
	sort.SliceStable(out, func(i, j int) bool {
		gi, gj := strings.ToLower(out[i].Group), strings.ToLower(out[j].Group)
		if gi != gj {
			return gi < gj
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func (m *Module) Save(item Macro) (Macro, error) {
	item.Name = strings.TrimSpace(item.Name)
	item.Group = strings.TrimSpace(item.Group)
	if item.Name == "" {
		return Macro{}, errors.New("macro name is required")
	}
	if len(item.Steps) == 0 {
		return Macro{}, errors.New("macro must have at least one step")
	}
	for i, s := range item.Steps {
		switch s.Kind {
		case "send", "delay":
		case "wait":
			if strings.TrimSpace(s.Text) == "" {
				return Macro{}, fmt.Errorf("step %d: wait pattern is empty", i+1)
			}
			if s.Regex {
				if _, err := regexp.Compile(s.Text); err != nil {
					return Macro{}, fmt.Errorf("step %d: invalid regex: %w", i+1, err)
				}
			}
		default:
			return Macro{}, fmt.Errorf("step %d: unknown kind %q", i+1, s.Kind)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if item.ID == "" {
		m.nextID++
		item.ID = fmt.Sprintf("m%d-%d", time.Now().UnixMilli(), m.nextID)
		m.macros = append(m.macros, item)
	} else {
		updated := false
		for i := range m.macros {
			if m.macros[i].ID == item.ID {
				m.macros[i] = item
				updated = true
				break
			}
		}
		if !updated {
			m.macros = append(m.macros, item)
		}
	}
	return item, m.saveLocked()
}

func (m *Module) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.macros[:0]
	for _, x := range m.macros {
		if x.ID != id {
			next = append(next, x)
		}
	}
	m.macros = next
	return m.saveLocked()
}

// ReplaceAll overwrites or merges saved macros (used by backup import).
func (m *Module) ReplaceAll(list []Macro, merge bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !merge {
		m.macros = append([]Macro(nil), list...)
		return m.saveLocked()
	}
	byID := map[string]int{}
	for i, x := range m.macros {
		byID[x.ID] = i
	}
	for _, x := range list {
		if idx, ok := byID[x.ID]; ok {
			m.macros[idx] = x
		} else {
			m.macros = append(m.macros, x)
		}
	}
	return m.saveLocked()
}

// Run executes macroID on sessionID asynchronously.
func (m *Module) Run(sessionID, macroID string) error {
	m.mu.Lock()
	if !m.on {
		m.mu.Unlock()
		return errors.New("Macros module is disabled")
	}
	if _, busy := m.running[sessionID]; busy {
		m.mu.Unlock()
		return errors.New("a macro is already running on this terminal")
	}
	var target *Macro
	for i := range m.macros {
		if m.macros[i].ID == macroID {
			cp := m.macros[i]
			cp.Steps = append([]Step(nil), cp.Steps...)
			target = &cp
			break
		}
	}
	if target == nil {
		m.mu.Unlock()
		return errors.New("macro not found")
	}
	baseCtx := m.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	m.running[sessionID] = cancel
	m.mu.Unlock()

	go m.exec(ctx, cancel, sessionID, *target)
	return nil
}

// StopRun cancels a running macro on sessionID.
func (m *Module) StopRun(sessionID string) {
	m.mu.Lock()
	cancel := m.running[sessionID]
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *Module) emitState(st RunState) {
	if m.emit != nil {
		m.emit.Emit(EventState, st)
	}
}

func (m *Module) exec(ctx context.Context, cancel context.CancelFunc, sessionID string, mac Macro) {
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.running, sessionID)
		m.mu.Unlock()
	}()

	total := len(mac.Steps)
	for i, step := range mac.Steps {
		if err := ctx.Err(); err != nil {
			m.emitState(RunState{SessionID: sessionID, MacroID: mac.ID, MacroName: mac.Name, Step: i + 1, Total: total, Running: false, Error: "canceled"})
			return
		}
		m.emitState(RunState{SessionID: sessionID, MacroID: mac.ID, MacroName: mac.Name, Step: i + 1, Total: total, Running: true})
		if err := m.runStep(ctx, sessionID, step); err != nil {
			m.emitState(RunState{SessionID: sessionID, MacroID: mac.ID, MacroName: mac.Name, Step: i + 1, Total: total, Running: false, Error: err.Error()})
			return
		}
	}
	m.emitState(RunState{SessionID: sessionID, MacroID: mac.ID, MacroName: mac.Name, Step: total, Total: total, Running: false})
}

func (m *Module) runStep(ctx context.Context, sessionID string, s Step) error {
	switch s.Kind {
	case "send":
		payload := s.Text
		if s.Enter {
			payload += "\r"
		}
		return m.terms.Write(sessionID, payload)
	case "delay":
		ms := s.DelayMs
		if ms <= 0 {
			return nil
		}
		t := time.NewTimer(time.Duration(ms) * time.Millisecond)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	case "wait":
		return m.waitFor(ctx, sessionID, s)
	default:
		return fmt.Errorf("unknown step kind %q", s.Kind)
	}
}

func (m *Module) waitFor(ctx context.Context, sessionID string, s Step) error {
	var re *regexp.Regexp
	if s.Regex {
		var err error
		re, err = regexp.Compile(s.Text)
		if err != nil {
			return err
		}
	}
	timeout := time.Duration(s.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	matched := make(chan error, 1)
	var bufMu sync.Mutex
	var buf strings.Builder

	unsub := m.terms.AddTap(func(info terminal.Info, data []byte) {
		if info.ID != sessionID {
			return
		}
		clean := sessionlog.StripANSI(string(data))
		bufMu.Lock()
		buf.WriteString(clean)
		// Keep sliding window capped at 16 KB.
		cur := buf.String()
		if len(cur) > 16384 {
			cur = cur[len(cur)-8192:]
			buf.Reset()
			buf.WriteString(cur)
		}
		hit := false
		if re != nil {
			hit = re.MatchString(cur)
		} else {
			hit = strings.Contains(cur, s.Text)
		}
		bufMu.Unlock()
		if hit {
			select {
			case matched <- nil:
			default:
			}
		}
	}, func(exitedID string) {
		if exitedID == sessionID {
			select {
			case matched <- errors.New("terminal session closed"):
			default:
			}
		}
	})
	defer unsub()

	select {
	case err := <-matched:
		return err
	case <-wctx.Done():
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("timed out waiting for %q", s.Text)
	}
}
