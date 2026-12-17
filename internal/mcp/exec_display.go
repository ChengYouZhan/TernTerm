package mcp

import (
	"bytes"
	"fmt"
	"io"
	"sync"
	"time"
)

// execDisplayBackend is a read-only virtual terminal backend backed by an io.Pipe.
// Output written to pw streams through terminal.Manager's pump to xterm.js and vtBuffer;
// user keyboard input to Write() is ignored (read-only).
type execDisplayBackend struct {
	pr        *io.PipeReader
	pw        *io.PipeWriter
	closedCh  chan struct{}
	closeOnce sync.Once
}

func newExecDisplayBackend() *execDisplayBackend {
	pr, pw := io.Pipe()
	return &execDisplayBackend{
		pr:       pr,
		pw:       pw,
		closedCh: make(chan struct{}),
	}
}

func (b *execDisplayBackend) Read(p []byte) (int, error) {
	return b.pr.Read(p)
}

func (b *execDisplayBackend) Write(p []byte) (int, error) {
	return len(p), nil
}

func (b *execDisplayBackend) Resize(cols, rows int) error {
	return nil
}

func (b *execDisplayBackend) Wait() error {
	<-b.closedCh
	return nil
}

func (b *execDisplayBackend) Close() error {
	b.closeOnce.Do(func() {
		_ = b.pw.Close()
		_ = b.pr.Close()
		close(b.closedCh)
	})
	return nil
}

// execDisplay formats and streams command headers, live stdout/stderr, and exit
// summaries into a read-only AI Exec terminal tab. All writes are best-effort.
type execDisplay struct {
	sessionID   string
	be          *execDisplayBackend
	mu          sync.Mutex
	atLineStart bool
}

func newExecDisplay(sessionID string, be *execDisplayBackend) *execDisplay {
	return &execDisplay{
		sessionID:   sessionID,
		be:          be,
		atLineStart: true,
	}
}

func (d *execDisplay) writeBestEffort(p []byte) {
	if len(p) == 0 || d.be == nil {
		return
	}
	_, _ = d.be.pw.Write(p)
}

// normalizeCRLF converts bare '\n' (not preceded by '\r') to "\r\n", updating prevCR.
func normalizeCRLF(p []byte, prevCR *bool) []byte {
	out := make([]byte, 0, len(p)+8)
	cr := false
	if prevCR != nil {
		cr = *prevCR
	}
	for _, b := range p {
		if b == '\n' && !cr {
			out = append(out, '\r', '\n')
		} else {
			out = append(out, b)
		}
		cr = (b == '\r')
	}
	if prevCR != nil {
		*prevCR = cr
	}
	return out
}

// WriteHeader writes a cyan timestamped header line and yellow "$ <command>" prompt.
func (d *execDisplay) WriteHeader(tool, target, command string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.atLineStart {
		d.writeBestEffort([]byte("\r\n"))
	}
	ts := time.Now().Format("15:04:05")
	cmdNorm := normalizeCRLF([]byte(command), nil)
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "\x1b[36m[%s] %s · %s\x1b[0m\r\n", ts, tool, target)
	buf.WriteString("\x1b[33m$ ")
	buf.Write(cmdNorm)
	buf.WriteString("\x1b[0m\r\n")
	d.writeBestEffort(buf.Bytes())
	d.atLineStart = true
}

// WriteFooter writes the colored exit/timeout summary with duration and trailing blank line.
func (d *execDisplay) WriteFooter(exitCode int, timedOut bool, durationMs int64) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.atLineStart {
		d.writeBestEffort([]byte("\r\n"))
	}
	var line string
	switch {
	case timedOut:
		line = fmt.Sprintf("\x1b[33m⏱ timed out (%dms)\x1b[0m\r\n\r\n", durationMs)
	case exitCode == 0:
		line = fmt.Sprintf("\x1b[32m✓ exit 0 (%dms)\x1b[0m\r\n\r\n", durationMs)
	default:
		line = fmt.Sprintf("\x1b[31m✕ exit %d (%dms)\x1b[0m\r\n\r\n", exitCode, durationMs)
	}
	d.writeBestEffort([]byte(line))
	d.atLineStart = true
}

type execStreamWriter struct {
	disp   *execDisplay
	isErr  bool
	prevCR bool
}

func (w *execStreamWriter) Write(p []byte) (int, error) {
	if len(p) == 0 || w.disp == nil {
		return len(p), nil
	}
	w.disp.mu.Lock()
	defer w.disp.mu.Unlock()
	norm := normalizeCRLF(p, &w.prevCR)
	if len(norm) > 0 {
		w.disp.atLineStart = norm[len(norm)-1] == '\n'
	}
	if w.isErr {
		var buf bytes.Buffer
		buf.Grow(len(norm) + 9)
		buf.WriteString("\x1b[31m")
		buf.Write(norm)
		buf.WriteString("\x1b[0m")
		w.disp.writeBestEffort(buf.Bytes())
	} else {
		w.disp.writeBestEffort(norm)
	}
	return len(p), nil
}

// StdoutWriter returns a best-effort writer that normalizes newlines and streams to the display tab.
func (d *execDisplay) StdoutWriter() io.Writer {
	if d == nil {
		return io.Discard
	}
	return &execStreamWriter{disp: d}
}

// StderrWriter returns a best-effort writer that normalizes newlines, wraps in red ANSI, and streams to the display tab.
func (d *execDisplay) StderrWriter() io.Writer {
	if d == nil {
		return io.Discard
	}
	return &execStreamWriter{disp: d, isErr: true}
}

func (m *Module) ensureExecDisplay(targetKey, title, machine, agentName, parentSessionID, deviceID string) (*execDisplay, string) {
	if m.deps.Terms == nil {
		return nil, ""
	}
	m.mu.Lock()
	if d, ok := m.execDisplays[targetKey]; ok {
		if _, alive := m.deps.Terms.Get(d.sessionID); alive {
			m.mu.Unlock()
			return d, d.sessionID
		}
		delete(m.execDisplays, targetKey)
	}
	if m.execDisplays == nil {
		m.execDisplays = map[string]*execDisplay{}
	}
	be := newExecDisplayBackend()
	info := m.deps.Terms.Attach("exec", title, machine, be)
	d := newExecDisplay(info.ID, be)
	m.execDisplays[targetKey] = d
	m.mu.Unlock()

	m.announceOpened(info, "", deviceID, parentSessionID, agentName)
	time.Sleep(50 * time.Millisecond)
	return d, info.ID
}
