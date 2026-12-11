// Package trigger is the "trigger" module: watches terminal output streams for
// matching text or regex patterns and runs actions (auto-send text, notify,
// highlight line) with cooldown and once-per-session loop protection.
package trigger

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"ternterm/internal/events"
	"ternterm/internal/terminal"
)

// EventHit is emitted whenever a trigger rule fires a UI-visible action.
const EventHit = "trigger:hit"

const (
	defaultCooldownMs = 1000
	defaultIdleFlush  = 120 * time.Millisecond
	maxLineBufBytes   = 8192
)

type Action struct {
	Type    string `json:"type"`              // send | notify | highlight
	Text    string `json:"text,omitempty"`    // send: supports \r \n \t \\ \xHH and $1..$9 regex groups
	DelayMs int    `json:"delayMs,omitempty"` // send: delay before writing
	Color   string `json:"color,omitempty"`   // highlight: CSS color
	Message string `json:"message,omitempty"` // notify: optional custom message (defaults to matched line)
}

type Rule struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Enabled    bool     `json:"enabled"`
	Kinds      []string `json:"kinds,omitempty"`   // empty = all kinds
	Machine    string   `json:"machine,omitempty"` // empty = all machines
	Pattern    string   `json:"pattern"`
	IsRegex    bool     `json:"isRegex,omitempty"`
	IgnoreCase bool     `json:"ignoreCase,omitempty"`
	Actions    []Action `json:"actions"`
	CooldownMs int      `json:"cooldownMs,omitempty"` // 0 -> defaultCooldownMs
	Once       bool     `json:"once,omitempty"`       // fire at most once per session
}

type HitEvent struct {
	SessionID string `json:"sessionId"`
	RuleID    string `json:"ruleId"`
	RuleName  string `json:"ruleName"`
	Action    string `json:"action"` // notify | highlight | send
	Color     string `json:"color,omitempty"`
	Message   string `json:"message,omitempty"`
	Line      string `json:"line"`
}

type TestResult struct {
	Matched bool     `json:"matched"`
	Lines   []string `json:"lines,omitempty"`
	Error   string   `json:"error,omitempty"`
}

type compiledRule struct {
	rule  Rule
	re    *regexp.Regexp
	lower string // pre-lowercased pattern when !IsRegex && IgnoreCase
}

type sessState struct {
	info      terminal.Info
	buf       bytes.Buffer
	timer     *time.Timer
	tailSent  bool
	paused    bool
	lastFired map[string]time.Time // ruleID -> last fire time
	firedOnce map[string]bool      // ruleID -> fired once
}

type Module struct {
	path      string
	terms     *terminal.Manager
	emit      events.Emitter
	idleFlush time.Duration

	mu       sync.Mutex
	on       bool
	rules    []compiledRule
	sessions map[string]*sessState
}

func New(path string, terms *terminal.Manager, emit events.Emitter) *Module {
	return &Module{
		path:      path,
		terms:     terms,
		emit:      emit,
		idleFlush: defaultIdleFlush,
		sessions:  map[string]*sessState{},
	}
}

func (*Module) ID() string           { return "trigger" }
func (*Module) Name() string         { return "Triggers" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(); err != nil {
		return err
	}
	m.on = true
	if m.terms != nil {
		m.terms.SetTaps(m.onOutput, m.onExit)
	}
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.on = false
	for _, st := range m.sessions {
		if st.timer != nil {
			st.timer.Stop()
		}
	}
	m.sessions = map[string]*sessState{}
	m.mu.Unlock()
	if m.terms != nil {
		m.terms.SetTaps(nil, nil)
	}
	return nil
}

func (m *Module) List() []Rule {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Rule, len(m.rules))
	for i, c := range m.rules {
		out[i] = c.rule
	}
	return out
}

func (m *Module) Save(r Rule) (Rule, error) {
	c, err := compileRule(r)
	if err != nil {
		return r, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.rule.ID == "" {
		c.rule.ID = fmt.Sprintf("trg-%d", time.Now().UnixNano())
	}
	replaced := false
	for i := range m.rules {
		if m.rules[i].rule.ID == c.rule.ID {
			m.rules[i] = c
			replaced = true
			break
		}
	}
	if !replaced {
		m.rules = append(m.rules, c)
	}
	return c.rule, m.saveLocked()
}

func (m *Module) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.rules[:0]
	for _, c := range m.rules {
		if c.rule.ID != id {
			out = append(out, c)
		}
	}
	m.rules = out
	return m.saveLocked()
}

// ReplaceAll merges or overwrites saved trigger rules (used by backup import).
func (m *Module) ReplaceAll(list []Rule, merge bool) error {
	compiled := make([]compiledRule, 0, len(list))
	for _, r := range list {
		c, err := compileRule(r)
		if err != nil {
			return err
		}
		if c.rule.ID == "" {
			c.rule.ID = fmt.Sprintf("trg-%d", time.Now().UnixNano())
		}
		compiled = append(compiled, c)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !merge {
		m.rules = compiled
		return m.saveLocked()
	}
	byID := map[string]int{}
	for i, c := range m.rules {
		byID[c.rule.ID] = i
	}
	for _, c := range compiled {
		if idx, ok := byID[c.rule.ID]; ok {
			m.rules[idx] = c
		} else {
			m.rules = append(m.rules, c)
		}
	}
	return m.saveLocked()
}

func (m *Module) SetSessionPaused(sessionID string, paused bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.sessions[sessionID]
	if st == nil {
		st = &sessState{
			info:      terminal.Info{ID: sessionID},
			lastFired: map[string]time.Time{},
			firedOnce: map[string]bool{},
		}
		m.sessions[sessionID] = st
	}
	st.paused = paused
}

func (m *Module) IsSessionPaused(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.sessions[sessionID]
	return st != nil && st.paused
}

// Test evaluates a candidate rule against sample text (for the Settings UI).
func (m *Module) Test(r Rule, sample string) TestResult {
	c, err := compileRule(r)
	if err != nil {
		return TestResult{Error: err.Error()}
	}
	var matched []string
	for _, raw := range strings.Split(sample, "\n") {
		line := stripANSI(raw)
		if ok, _ := c.match(line); ok {
			matched = append(matched, line)
		}
	}
	return TestResult{Matched: len(matched) > 0, Lines: matched}
}

func compileRule(r Rule) (compiledRule, error) {
	r.Name = strings.TrimSpace(r.Name)
	r.Pattern = strings.TrimSpace(r.Pattern)
	if r.Pattern == "" {
		return compiledRule{}, errors.New("pattern is required")
	}
	if r.Name == "" {
		r.Name = r.Pattern
	}
	if len(r.Actions) == 0 {
		return compiledRule{}, errors.New("at least one action is required")
	}
	for _, a := range r.Actions {
		switch a.Type {
		case "send", "notify", "highlight":
		default:
			return compiledRule{}, fmt.Errorf("unknown action type %q", a.Type)
		}
	}
	c := compiledRule{rule: r}
	if r.IsRegex {
		pat := r.Pattern
		if r.IgnoreCase {
			pat = "(?i)" + pat
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return compiledRule{}, fmt.Errorf("invalid regex: %w", err)
		}
		c.re = re
	} else if r.IgnoreCase {
		c.lower = strings.ToLower(r.Pattern)
	}
	return c, nil
}

func (c compiledRule) appliesTo(info terminal.Info) bool {
	if !c.rule.Enabled {
		return false
	}
	if len(c.rule.Kinds) > 0 {
		found := false
		for _, k := range c.rule.Kinds {
			if k == info.Kind {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if m := strings.TrimSpace(c.rule.Machine); m != "" {
		if !strings.Contains(strings.ToLower(info.Machine), strings.ToLower(m)) {
			return false
		}
	}
	return true
}

func (c compiledRule) match(line string) (bool, []int) {
	if c.re != nil {
		idx := c.re.FindStringSubmatchIndex(line)
		return idx != nil, idx
	}
	if c.rule.IgnoreCase {
		return strings.Contains(strings.ToLower(line), c.lower), nil
	}
	return strings.Contains(line, c.rule.Pattern), nil
}

func (m *Module) onOutput(info terminal.Info, data []byte) {
	m.mu.Lock()
	if !m.on || len(m.rules) == 0 {
		m.mu.Unlock()
		return
	}
	st := m.sessions[info.ID]
	if st == nil {
		st = &sessState{
			info:      info,
			lastFired: map[string]time.Time{},
			firedOnce: map[string]bool{},
		}
		m.sessions[info.ID] = st
	} else {
		st.info = info
	}
	if st.paused {
		m.mu.Unlock()
		return
	}

	st.buf.Write(data)
	st.tailSent = false
	if st.buf.Len() > maxLineBufBytes {
		b := st.buf.Bytes()
		keep := append([]byte(nil), b[len(b)-maxLineBufBytes:]...)
		st.buf.Reset()
		st.buf.Write(keep)
	}

	var lines []string
	for {
		b := st.buf.Bytes()
		nl := bytes.IndexByte(b, '\n')
		if nl < 0 {
			break
		}
		lines = append(lines, string(b[:nl]))
		st.buf.Next(nl + 1)
	}

	// Schedule an idle-tail check for prompts that don't end with '\n'
	// (e.g. "login: ", "Password:", "Hit any key to stop autoboot:").
	if st.timer != nil {
		st.timer.Stop()
	}
	if st.buf.Len() > 0 {
		sid := info.ID
		st.timer = time.AfterFunc(m.idleFlush, func() { m.flushTail(sid) })
	}

	var pending []pendingFire
	for _, raw := range lines {
		pending = append(pending, m.evalLocked(st, stripANSI(raw))...)
	}
	m.mu.Unlock()

	for _, p := range pending {
		m.execute(p)
	}
}

func (m *Module) flushTail(sessionID string) {
	m.mu.Lock()
	st := m.sessions[sessionID]
	if !m.on || st == nil || st.paused || st.tailSent || st.buf.Len() == 0 {
		m.mu.Unlock()
		return
	}
	st.tailSent = true
	line := stripANSI(st.buf.String())
	pending := m.evalLocked(st, line)
	m.mu.Unlock()

	for _, p := range pending {
		m.execute(p)
	}
}

func (m *Module) onExit(sessionID string) {
	m.mu.Lock()
	if st, ok := m.sessions[sessionID]; ok {
		if st.timer != nil {
			st.timer.Stop()
		}
		delete(m.sessions, sessionID)
	}
	m.mu.Unlock()
}

type pendingFire struct {
	sessionID string
	rule      Rule
	action    Action
	line      string
	sendText  string
}

func (m *Module) evalLocked(st *sessState, line string) []pendingFire {
	if line == "" {
		return nil
	}
	now := time.Now()
	var out []pendingFire
	for _, c := range m.rules {
		if !c.appliesTo(st.info) {
			continue
		}
		if c.rule.Once && st.firedOnce[c.rule.ID] {
			continue
		}
		cd := c.rule.CooldownMs
		if cd <= 0 {
			cd = defaultCooldownMs
		}
		if last, ok := st.lastFired[c.rule.ID]; ok && now.Sub(last) < time.Duration(cd)*time.Millisecond {
			continue
		}
		ok, submatch := c.match(line)
		if !ok {
			continue
		}
		st.lastFired[c.rule.ID] = now
		if c.rule.Once {
			st.firedOnce[c.rule.ID] = true
		}
		for _, a := range c.rule.Actions {
			pf := pendingFire{
				sessionID: st.info.ID,
				rule:      c.rule,
				action:    a,
				line:      line,
			}
			if a.Type == "send" {
				txt := a.Text
				if c.re != nil && submatch != nil {
					txt = string(c.re.ExpandString(nil, txt, line, submatch))
				}
				pf.sendText = unescapeSend(txt)
			}
			out = append(out, pf)
		}
	}
	return out
}

func (m *Module) execute(p pendingFire) {
	switch p.action.Type {
	case "send":
		send := func() {
			if m.terms != nil && p.sendText != "" {
				_ = m.terms.Write(p.sessionID, p.sendText)
			}
		}
		if p.action.DelayMs > 0 {
			time.AfterFunc(time.Duration(p.action.DelayMs)*time.Millisecond, send)
		} else {
			send()
		}
		if m.emit != nil {
			m.emit.Emit(EventHit, HitEvent{
				SessionID: p.sessionID,
				RuleID:    p.rule.ID,
				RuleName:  p.rule.Name,
				Action:    "send",
				Line:      p.line,
			})
		}
	case "notify":
		msg := strings.TrimSpace(p.action.Message)
		if msg == "" {
			msg = p.line
		}
		if m.emit != nil {
			m.emit.Emit(EventHit, HitEvent{
				SessionID: p.sessionID,
				RuleID:    p.rule.ID,
				RuleName:  p.rule.Name,
				Action:    "notify",
				Message:   msg,
				Line:      p.line,
			})
		}
	case "highlight":
		color := strings.TrimSpace(p.action.Color)
		if color == "" {
			color = "#f0b429"
		}
		if m.emit != nil {
			m.emit.Emit(EventHit, HitEvent{
				SessionID: p.sessionID,
				RuleID:    p.rule.ID,
				RuleName:  p.rule.Name,
				Action:    "highlight",
				Color:     color,
				Line:      p.line,
			})
		}
	}
}

func (m *Module) loadLocked() error {
	if m.path == "" {
		return nil
	}
	b, err := os.ReadFile(m.path)
	if errors.Is(err, fs.ErrNotExist) {
		m.rules = nil
		return nil
	}
	if err != nil {
		return err
	}
	var raw []Rule
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	compiled := make([]compiledRule, 0, len(raw))
	for _, r := range raw {
		if c, err := compileRule(r); err == nil {
			compiled = append(compiled, c)
		}
	}
	m.rules = compiled
	return nil
}

func (m *Module) saveLocked() error {
	if m.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return err
	}
	raw := make([]Rule, len(m.rules))
	for i, c := range m.rules {
		raw[i] = c.rule
	}
	b, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

// stripANSI removes CSI, OSC, and 2-byte ESC sequences as well as '\r' so
// trigger rules can match clean visible text.
func stripANSI(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\r' {
			i++
			continue
		}
		if c == 0x1b && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case '[': // CSI: ESC [ ... final byte (0x40..0x7E)
				i += 2
				for i < len(s) && (s[i] < 0x40 || s[i] > 0x7E) {
					i++
				}
				if i < len(s) {
					i++
				}
				continue
			case ']': // OSC: ESC ] ... (BEL or ESC \)
				i += 2
				for i < len(s) {
					if s[i] == 0x07 {
						i++
						break
					}
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
				continue
			default:
				i += 2
				continue
			}
		}
		out.WriteByte(c)
		i++
	}
	return out.String()
}

// unescapeSend turns \r, \n, \t, \\, and \xHH escapes into raw bytes.
func unescapeSend(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'r':
				out.WriteByte('\r')
				i++
				continue
			case 'n':
				out.WriteByte('\n')
				i++
				continue
			case 't':
				out.WriteByte('\t')
				i++
				continue
			case '\\':
				out.WriteByte('\\')
				i++
				continue
			case 'x':
				if i+3 < len(s) {
					if b, err := hex.DecodeString(s[i+2 : i+4]); err == nil && len(b) == 1 {
						out.WriteByte(b[0])
						i += 3
						continue
					}
				}
			}
		}
		out.WriteByte(s[i])
	}
	return out.String()
}
