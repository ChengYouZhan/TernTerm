package terminal

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	// ErrDisconnected is returned when a session closes while waiting for output.
	ErrDisconnected = errors.New("terminal: session disconnected")
	// ErrTimeout is returned when Expect expires before matching.
	ErrTimeout = errors.New("terminal: expect timeout")
)

// StripANSI removes terminal escape sequences, carriage-return overwrites,
// backspaces, and BEL characters from raw output.
func StripANSI(s string) string {
	b := newVTBuffer(1<<20, 1<<24)
	b.Write([]byte(s))
	return b.Dump()
}

// TailLines returns up to n most recent ANSI-stripped output lines for a session.
func (m *Manager) TailLines(sessionID string, n int) ([]string, error) {
	s, err := m.get(sessionID)
	if err != nil {
		return nil, err
	}
	if s.buf == nil {
		return nil, nil
	}
	return s.buf.Tail(n), nil
}

// Cursor returns the current monotonic cleaned-output byte offset for a session.
func (m *Manager) Cursor(sessionID string) (uint64, error) {
	s, err := m.get(sessionID)
	if err != nil {
		return 0, err
	}
	if s.buf == nil {
		return 0, nil
	}
	return s.buf.Cursor(), nil
}

// ReadResult describes cleaned terminal output returned by ReadSince.
type ReadResult struct {
	Lines       []string `json:"lines"`
	Cursor      uint64   `json:"cursor"`
	NextCursor  uint64   `json:"nextCursor"`
	Truncated   bool     `json:"truncated"`
	CurrentLine string   `json:"currentLine"`
}

// ReadSince returns cleaned output lines for sessionID. When sinceCursor is nil,
// it returns up to the last `lines` lines (default 50, max 500). When
// sinceCursor is provided, it returns only output produced after that cursor,
// capped by `lines` and `maxBytes` (default 32768).
func (m *Manager) ReadSince(sessionID string, sinceCursor *uint64, lines, maxBytes int) (ReadResult, error) {
	s, err := m.get(sessionID)
	if err != nil {
		return ReadResult{}, err
	}
	if lines <= 0 {
		lines = 50
	}
	if lines > 500 {
		lines = 500
	}
	if maxBytes <= 0 {
		maxBytes = 32768
	}
	if s.buf == nil {
		return ReadResult{}, nil
	}
	if sinceCursor == nil {
		tail := s.buf.Tail(lines)
		cur := s.buf.Cursor()
		return ReadResult{
			Lines:       tail,
			Cursor:      cur,
			NextCursor:  cur,
			Truncated:   false,
			CurrentLine: s.buf.CurrentLine(),
		}, nil
	}
	out, cur, next, trunc, curLine := s.buf.ReadSince(*sinceCursor, lines, maxBytes)
	return ReadResult{
		Lines:       out,
		Cursor:      cur,
		NextCursor:  next,
		Truncated:   trunc,
		CurrentLine: curLine,
	}, nil
}

// ExpectResult describes a successful Expect match.
type ExpectResult struct {
	Matched string   `json:"matched"`
	Line    string   `json:"line"`
	Groups  []string `json:"groups,omitempty"`
	Cursor  uint64   `json:"cursor"`
	Output  string   `json:"output,omitempty"`
}

// Expect blocks until incoming ANSI-stripped output on sessionID matches
// pattern (substring when isRegex is false, regular expression when true),
// until timeout expires, until the session disconnects, or until ctx cancels.
func (m *Manager) Expect(ctx context.Context, sessionID, pattern string, isRegex bool, timeout time.Duration) (ExpectResult, error) {
	return m.ExpectSince(ctx, sessionID, nil, pattern, isRegex, timeout)
}

// ExpectSince behaves like Expect, except when sinceCursor is non-nil it first
// scans already-buffered cleaned output starting at *sinceCursor to avoid any
// race condition between sending input and starting to wait.
func (m *Manager) ExpectSince(ctx context.Context, sessionID string, sinceCursor *uint64, pattern string, isRegex bool, timeout time.Duration) (ExpectResult, error) {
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
	s, err := m.get(sessionID)
	if err != nil {
		return ExpectResult{}, ErrDisconnected
	}

	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	startCursor := s.buf.Cursor()
	if sinceCursor != nil {
		startCursor = *sinceCursor
	}

	check := func() (ExpectResult, bool) {
		text, endCur := s.buf.TextSince(startCursor, 128*1024)
		if text == "" {
			return ExpectResult{}, false
		}
		if isRegex {
			if loc := re.FindStringSubmatchIndex(text); loc != nil {
				matched := text[loc[0]:loc[1]]
				groups := re.FindStringSubmatch(text)
				line := extractLineAt(text, loc[0])
				out := text
				if len(out) > 16*1024 {
					out = out[len(out)-16*1024:]
				}
				return ExpectResult{Matched: matched, Line: line, Groups: groups, Cursor: endCur, Output: out}, true
			}
		} else {
			if idx := strings.Index(text, pattern); idx >= 0 {
				line := extractLineAt(text, idx)
				out := text
				if len(out) > 16*1024 {
					out = out[len(out)-16*1024:]
				}
				return ExpectResult{Matched: pattern, Line: line, Cursor: endCur, Output: out}, true
			}
		}
		return ExpectResult{}, false
	}

	for {
		ch := s.buf.Changed()
		if res, ok := check(); ok {
			return res, nil
		}
		select {
		case <-ch:
			continue
		case <-s.closedCh:
			if res, ok := check(); ok {
				return res, nil
			}
			return ExpectResult{}, ErrDisconnected
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return ExpectResult{}, ErrTimeout
			}
			return ExpectResult{}, ctx.Err()
		}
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

// WaitIdleSince waits until output arrives after startCursor and then remains
// idle (no new output) for `idle` duration, or until `timeout` elapses. It
// returns the cleaned output accumulated since startCursor and whether the
// idle period was reached before timeout.
func (m *Manager) WaitIdleSince(ctx context.Context, sessionID string, sinceCursor *uint64, idle, timeout time.Duration, lines, maxBytes int) (ReadResult, bool, error) {
	if idle <= 0 {
		idle = 500 * time.Millisecond
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	s, err := m.get(sessionID)
	if err != nil {
		return ReadResult{}, false, ErrDisconnected
	}

	startCursor := s.buf.Cursor()
	if sinceCursor != nil {
		startCursor = *sinceCursor
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var idleTimer *time.Timer
	var idleCh <-chan time.Time
	resetIdle := func() {
		if idleTimer == nil {
			idleTimer = time.NewTimer(idle)
			idleCh = idleTimer.C
			return
		}
		if !idleTimer.Stop() {
			select {
			case <-idleTimer.C:
			default:
			}
		}
		idleTimer.Reset(idle)
		idleCh = idleTimer.C
	}
	defer func() {
		if idleTimer != nil {
			idleTimer.Stop()
		}
	}()

	lastCur := startCursor
	if cur := s.buf.Cursor(); cur > lastCur {
		lastCur = cur
		resetIdle()
	}

	for {
		ch := s.buf.Changed()
		if cur := s.buf.Cursor(); cur > lastCur {
			lastCur = cur
			resetIdle()
		}
		select {
		case <-ch:
			if cur := s.buf.Cursor(); cur > lastCur {
				lastCur = cur
				resetIdle()
			}
		case <-idleCh:
			res, rerr := m.ReadSince(sessionID, &startCursor, lines, maxBytes)
			return res, true, rerr
		case <-s.closedCh:
			res, rerr := m.ReadSince(sessionID, &startCursor, lines, maxBytes)
			if rerr != nil {
				return ReadResult{}, false, ErrDisconnected
			}
			return res, false, nil
		case <-ctx.Done():
			res, rerr := m.ReadSince(sessionID, &startCursor, lines, maxBytes)
			if rerr != nil {
				return ReadResult{}, false, ctx.Err()
			}
			return res, false, nil
		}
	}
}
