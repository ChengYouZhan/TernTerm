package terminal

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	// ErrDisconnected is returned when a session closes while waiting for output.
	ErrDisconnected = errors.New("terminal: session disconnected")
	// ErrTimeout is returned when Expect expires before matching.
	ErrTimeout = errors.New("terminal: expect timeout")
)

// ansiRe strips common ANSI/VT100 escape sequences (CSI, OSC, and 2-byte ESC).
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// StripANSI removes terminal escape sequences and carriage returns from raw output.
func StripANSI(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	return strings.ReplaceAll(s, "\r", "")
}

// lineRing keeps the last maxLines ANSI-stripped lines of terminal output.
type lineRing struct {
	mu       sync.Mutex
	maxLines int
	lines    []string
	partial  strings.Builder
}

func newLineRing(maxLines int) *lineRing {
	if maxLines <= 0 {
		maxLines = 2000
	}
	return &lineRing{maxLines: maxLines}
}

func (r *lineRing) Write(raw []byte) {
	if len(raw) == 0 {
		return
	}
	clean := StripANSI(string(raw))
	r.mu.Lock()
	defer r.mu.Unlock()
	for len(clean) > 0 {
		idx := strings.IndexByte(clean, '\n')
		if idx < 0 {
			r.partial.WriteString(clean)
			// Guard against unbounded single-line output without newlines.
			if r.partial.Len() > 64*1024 {
				r.appendLineLocked(r.partial.String())
				r.partial.Reset()
			}
			break
		}
		r.partial.WriteString(clean[:idx])
		r.appendLineLocked(r.partial.String())
		r.partial.Reset()
		clean = clean[idx+1:]
	}
}

func (r *lineRing) appendLineLocked(line string) {
	r.lines = append(r.lines, line)
	if len(r.lines) > r.maxLines {
		drop := len(r.lines) - r.maxLines
		r.lines = append([]string(nil), r.lines[drop:]...)
	}
}

func (r *lineRing) Tail(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	total := len(r.lines)
	hasPartial := r.partial.Len() > 0
	all := make([]string, 0, total+1)
	all = append(all, r.lines...)
	if hasPartial {
		all = append(all, r.partial.String())
	}
	if n <= 0 || n >= len(all) {
		return all
	}
	return all[len(all)-n:]
}

// TailLines returns up to n most recent ANSI-stripped output lines for a session.
func (m *Manager) TailLines(sessionID string, n int) ([]string, error) {
	s, err := m.get(sessionID)
	if err != nil {
		return nil, err
	}
	if s.ring == nil {
		return nil, nil
	}
	return s.ring.Tail(n), nil
}

// ExpectResult describes a successful Expect match.
type ExpectResult struct {
	Matched string   `json:"matched"`
	Line    string   `json:"line"`
	Groups  []string `json:"groups,omitempty"`
}

// Expect blocks until incoming ANSI-stripped output on sessionID matches
// pattern (substring when isRegex is false, regular expression when true),
// until timeout expires, until the session disconnects, or until ctx cancels.
func (m *Manager) Expect(ctx context.Context, sessionID, pattern string, isRegex bool, timeout time.Duration) (ExpectResult, error) {
	if pattern == "" {
		return ExpectResult{}, errors.New("terminal: expect pattern is empty")
	}
	var re *regexp.Regexp
	if isRegex {
		var err error
		re, err = regexp.Compile(pattern)
		if err != nil {
			return ExpectResult{}, fmt.Errorf("terminal: invalid regex %q: %w", pattern, err)
		}
	}
	if _, err := m.get(sessionID); err != nil {
		return ExpectResult{}, ErrDisconnected
	}

	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	type outcome struct {
		res ExpectResult
		err error
	}
	done := make(chan outcome, 1)

	var mu sync.Mutex
	var buf strings.Builder
	resolved := false

	finish := func(res ExpectResult, err error) {
		if resolved {
			return
		}
		resolved = true
		select {
		case done <- outcome{res: res, err: err}:
		default:
		}
	}

	unsub := m.AddTap(func(info Info, data []byte) {
		if info.ID != sessionID {
			return
		}
		clean := StripANSI(string(data))
		if clean == "" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if resolved {
			return
		}
		buf.WriteString(clean)
		// Cap rolling window to 128 KB so long-running waits don't grow unbounded.
		if buf.Len() > 128*1024 {
			s := buf.String()
			buf.Reset()
			buf.WriteString(s[len(s)-64*1024:])
		}
		text := buf.String()
		if isRegex {
			if loc := re.FindStringSubmatchIndex(text); loc != nil {
				matched := text[loc[0]:loc[1]]
				groups := re.FindStringSubmatch(text)
				line := extractLineAt(text, loc[0])
				finish(ExpectResult{Matched: matched, Line: line, Groups: groups}, nil)
			}
		} else {
			if idx := strings.Index(text, pattern); idx >= 0 {
				line := extractLineAt(text, idx)
				finish(ExpectResult{Matched: pattern, Line: line}, nil)
			}
		}
	}, func(exitedID string) {
		if exitedID != sessionID {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		finish(ExpectResult{}, ErrDisconnected)
	})
	defer unsub()

	// Re-check session existence after subscribing to avoid race with exit.
	if _, err := m.get(sessionID); err != nil {
		return ExpectResult{}, ErrDisconnected
	}

	select {
	case out := <-done:
		return out.res, out.err
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ExpectResult{}, ErrTimeout
		}
		return ExpectResult{}, ctx.Err()
	}
}

func extractLineAt(text string, pos int) string {
	start := strings.LastIndexByte(text[:pos], '\n')
	if start < 0 {
		start = 0
	} else {
		start++
	}
	end := strings.IndexByte(text[pos:], '\n')
	if end < 0 {
		return text[start:]
	}
	return text[start : pos+end]
}
