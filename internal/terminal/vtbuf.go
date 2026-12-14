package terminal

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	defaultVTMaxLines = 4000
	defaultVTMaxBytes = 256 * 1024
	maxCurrentLineLen = 64 * 1024
)

type vtLine struct {
	startOffset uint64 // monotonic byte offset where this line starts
	text        string // cleaned line without trailing '\n'
}

type vtState uint8

const (
	vtGround vtState = iota
	vtEscape
	vtCSI
	vtOSC
	vtOSCEsc
	vtStr    // DCS / APC / PM / SOS
	vtStrEsc // saw ESC inside DCS/APC/PM/SOS
	vtCharset
)

// vtBuffer is a thread-safe stateful VT/ANSI stream cleaner and rolling
// line buffer with a monotonic byte cursor.
//
// It handles escape sequences split across Write() boundaries (CSI including
// colon-separated SGR like 38:5:185, OSC, DCS/APC/PM/SOS, charset designators
// like ESC ( B, and 2-byte escapes like ESC = / ESC >), simulates intra-line
// cursor edits (\r, \b, CSI K/G/C/D) so progress bars and prompt redraws do not
// leave garbage, tracks alternate-screen mode (?1049h / ?1047h / ?47h), and
// broadcasts changes on a channel for race-free waiters.
type vtBuffer struct {
	mu       sync.Mutex
	maxLines int
	maxBytes int

	// Parser state (persisted across Write calls)
	state  vtState
	params strings.Builder
	utf8   []byte // incomplete UTF-8 lead/continuation bytes

	// Screen state
	altScreen bool
	curLine   []rune
	col       int

	// Rolling finalized lines with monotonic offsets
	lines      []vtLine
	lineBytes  int
	baseOffset uint64
	endOffset  uint64 // offset right after last finalized line's '\n'

	// Broadcast channel closed and replaced on every Write that changes output.
	changed chan struct{}
}

func newVTBuffer(maxLines, maxBytes int) *vtBuffer {
	if maxLines <= 0 {
		maxLines = defaultVTMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = defaultVTMaxBytes
	}
	return &vtBuffer{
		maxLines: maxLines,
		maxBytes: maxBytes,
		changed:  make(chan struct{}),
	}
}

func (b *vtBuffer) Write(raw []byte) {
	if len(raw) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	dirty := false
	for _, c := range raw {
		if b.processByteLocked(c) {
			dirty = true
		}
	}
	if dirty {
		close(b.changed)
		b.changed = make(chan struct{})
	}
}

func (b *vtBuffer) processByteLocked(c byte) bool {
	switch b.state {
	case vtEscape:
		switch {
		case c == '[':
			b.state = vtCSI
			b.params.Reset()
		case c == ']':
			b.state = vtOSC
		case c == 'P' || c == 'X' || c == '^' || c == '_':
			b.state = vtStr
		case c >= 0x20 && c <= 0x2f:
			// Charset designator or intermediate byte (e.g. ESC ( B)
			b.state = vtCharset
		default:
			// 2-byte escape sequence (e.g. ESC =, ESC >, ESC c)
			b.state = vtGround
		}
		return false

	case vtCharset:
		if c >= 0x30 && c <= 0x7e {
			b.state = vtGround
		} else if c == 0x1b {
			b.state = vtEscape
		}
		return false

	case vtCSI:
		if c == 0x1b {
			b.state = vtEscape
			return false
		}
		if c >= 0x40 && c <= 0x7e {
			b.handleCSILocked(b.params.String(), c)
			b.params.Reset()
			b.state = vtGround
			return true
		}
		if b.params.Len() < 128 {
			b.params.WriteByte(c)
		}
		return false

	case vtOSC:
		if c == 0x07 {
			b.state = vtGround
		} else if c == 0x1b {
			b.state = vtOSCEsc
		}
		return false

	case vtOSCEsc:
		if c == '\\' {
			b.state = vtGround
		} else if c == 0x1b {
			b.state = vtOSCEsc
		} else {
			b.state = vtOSC
		}
		return false

	case vtStr:
		if c == 0x1b {
			b.state = vtStrEsc
		}
		return false

	case vtStrEsc:
		if c == '\\' {
			b.state = vtGround
		} else if c == 0x1b {
			b.state = vtStrEsc
		} else {
			b.state = vtStr
		}
		return false
	}

	// vtGround
	if c == 0x1b {
		b.utf8 = b.utf8[:0]
		b.state = vtEscape
		return false
	}

	if len(b.utf8) > 0 {
		if c < 0x80 || c >= 0xc0 {
			// Invalid continuation; drop incomplete sequence and handle c normally.
			b.utf8 = b.utf8[:0]
		} else {
			b.utf8 = append(b.utf8, c)
			if utf8.FullRune(b.utf8) {
				r, _ := utf8.DecodeRune(b.utf8)
				b.utf8 = b.utf8[:0]
				if r != utf8.RuneError {
					b.putRuneLocked(r)
					return true
				}
			}
			return false
		}
	}

	if c >= 0x80 {
		b.utf8 = append(b.utf8[:0], c)
		if utf8.FullRune(b.utf8) {
			r, _ := utf8.DecodeRune(b.utf8)
			b.utf8 = b.utf8[:0]
			if r != utf8.RuneError {
				b.putRuneLocked(r)
				return true
			}
		}
		return false
	}

	switch c {
	case '\n':
		b.commitLineLocked()
		return true
	case '\r':
		b.col = 0
		return true
	case '\b':
		if b.col > 0 {
			b.col--
		}
		return true
	case '\t':
		b.putRuneLocked('\t')
		return true
	case 0x07: // BEL
		return false
	default:
		if c < 0x20 || c == 0x7f {
			return false
		}
		b.putRuneLocked(rune(c))
		return true
	}
}

func (b *vtBuffer) putRuneLocked(r rune) {
	if b.col < len(b.curLine) {
		b.curLine[b.col] = r
	} else {
		for len(b.curLine) < b.col {
			b.curLine = append(b.curLine, ' ')
		}
		b.curLine = append(b.curLine, r)
	}
	b.col++
	if len(b.curLine) > maxCurrentLineLen {
		b.commitLineLocked()
	}
}

func (b *vtBuffer) handleCSILocked(params string, final byte) {
	switch final {
	case 'K': // Erase in Line
		mode := parseFirstInt(params, 0)
		switch mode {
		case 0: // cursor to end of line
			if b.col < len(b.curLine) {
				b.curLine = b.curLine[:b.col]
			}
		case 1: // start of line to cursor
			end := b.col + 1
			if end > len(b.curLine) {
				end = len(b.curLine)
			}
			for i := 0; i < end; i++ {
				b.curLine[i] = ' '
			}
		case 2: // entire line
			b.curLine = b.curLine[:0]
			b.col = 0
		}

	case 'G': // Cursor Horizontal Absolute (1-based)
		n := parseFirstInt(params, 1)
		if n < 1 {
			n = 1
		}
		b.col = n - 1

	case 'C': // Cursor Forward
		n := parseFirstInt(params, 1)
		if n < 1 {
			n = 1
		}
		b.col += n

	case 'D': // Cursor Backward
		n := parseFirstInt(params, 1)
		if n < 1 {
			n = 1
		}
		if n > b.col {
			b.col = 0
		} else {
			b.col -= n
		}

	case 'h', 'l': // Set / Reset Mode (alternate screen detection)
		if strings.HasPrefix(params, "?") {
			enter := final == 'h'
			for _, part := range strings.Split(params[1:], ";") {
				switch part {
				case "1049", "1047", "47":
					b.altScreen = enter
				}
			}
		}
	}
}

func parseFirstInt(params string, def int) int {
	p := params
	if i := strings.IndexByte(p, ';'); i >= 0 {
		p = p[:i]
	}
	if i := strings.IndexByte(p, ':'); i >= 0 {
		p = p[:i]
	}
	p = strings.TrimLeft(p, "?><=!")
	if p == "" {
		return def
	}
	v, err := strconv.Atoi(p)
	if err != nil {
		return def
	}
	return v
}

func (b *vtBuffer) commitLineLocked() {
	line := string(b.curLine)
	b.curLine = b.curLine[:0]
	b.col = 0

	start := b.endOffset
	b.lines = append(b.lines, vtLine{startOffset: start, text: line})
	b.lineBytes += len(line) + 1
	b.endOffset += uint64(len(line) + 1)

	b.pruneLocked()
}

func (b *vtBuffer) pruneLocked() {
	drop := 0
	for drop < len(b.lines) && (len(b.lines)-drop > b.maxLines || b.lineBytes > b.maxBytes) {
		b.lineBytes -= len(b.lines[drop].text) + 1
		drop++
	}
	if drop > 0 {
		if drop >= len(b.lines) {
			b.lines = nil
			b.baseOffset = b.endOffset
		} else {
			b.lines = append([]vtLine(nil), b.lines[drop:]...)
			b.baseOffset = b.lines[0].startOffset
		}
	}
}

func (b *vtBuffer) Cursor() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.endOffset + uint64(len(string(b.curLine)))
}

func (b *vtBuffer) CurrentLine() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.curLine)
}

func (b *vtBuffer) AltScreen() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.altScreen
}

func (b *vtBuffer) Changed() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.changed
}

// Tail returns up to n most recent cleaned lines (including the current partial line).
func (b *vtBuffer) Tail(n int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	hasCur := len(b.curLine) > 0
	total := len(b.lines)
	if hasCur {
		total++
	}
	if n <= 0 || n > total {
		n = total
	}
	out := make([]string, 0, n)
	startIdx := total - n
	for i := startIdx; i < len(b.lines); i++ {
		out = append(out, b.lines[i].text)
	}
	if hasCur {
		out = append(out, string(b.curLine))
	}
	return out
}

// ReadSince returns cleaned lines starting at or after the monotonic offset `since`.
func (b *vtBuffer) ReadSince(since uint64, maxLines, maxBytes int) (lines []string, cursor, nextCursor uint64, truncated bool, currentLine string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	curStr := string(b.curLine)
	endCur := b.endOffset + uint64(len(curStr))
	currentLine = curStr
	cursor = since
	nextCursor = endCur

	if since < b.baseOffset {
		truncated = true
		since = b.baseOffset
	}
	if since >= endCur {
		return nil, since, endCur, truncated, currentLine
	}

	totalBytes := 0
	for _, l := range b.lines {
		lineEnd := l.startOffset + uint64(len(l.text)+1)
		if lineEnd <= since {
			continue
		}
		text := l.text
		if since > l.startOffset {
			skip := int(since - l.startOffset)
			if skip < len(text) {
				text = text[skip:]
			} else {
				text = ""
			}
		}
		if maxLines > 0 && len(lines) >= maxLines {
			truncated = true
			nextCursor = l.startOffset
			return lines, since, nextCursor, truncated, currentLine
		}
		if maxBytes > 0 && totalBytes+len(text)+1 > maxBytes && len(lines) > 0 {
			truncated = true
			nextCursor = l.startOffset
			return lines, since, nextCursor, truncated, currentLine
		}
		lines = append(lines, text)
		totalBytes += len(text) + 1
	}

	if len(curStr) > 0 && b.endOffset+uint64(len(curStr)) > since {
		part := curStr
		if since > b.endOffset {
			skip := int(since - b.endOffset)
			if skip < len(part) {
				part = part[skip:]
			} else {
				part = ""
			}
		}
		if part != "" {
			if maxLines > 0 && len(lines) >= maxLines {
				truncated = true
				nextCursor = b.endOffset
				return lines, since, nextCursor, truncated, currentLine
			}
			if maxBytes > 0 && totalBytes+len(part) > maxBytes && len(lines) > 0 {
				truncated = true
				nextCursor = b.endOffset
				return lines, since, nextCursor, truncated, currentLine
			}
			lines = append(lines, part)
		}
	}

	return lines, since, endCur, truncated, currentLine
}

// TextSince returns the cleaned text starting at monotonic offset `since` up to
// maxBytes (keeping the tail if truncated), along with the current end cursor.
func (b *vtBuffer) TextSince(since uint64, maxBytes int) (string, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()

	curStr := string(b.curLine)
	endCur := b.endOffset + uint64(len(curStr))
	if since < b.baseOffset {
		since = b.baseOffset
	}
	if since >= endCur {
		return "", endCur
	}

	var sb strings.Builder
	for _, l := range b.lines {
		lineEnd := l.startOffset + uint64(len(l.text)+1)
		if lineEnd <= since {
			continue
		}
		if since > l.startOffset {
			skip := int(since - l.startOffset)
			if skip < len(l.text) {
				sb.WriteString(l.text[skip:])
			}
			sb.WriteByte('\n')
		} else {
			sb.WriteString(l.text)
			sb.WriteByte('\n')
		}
	}
	if len(curStr) > 0 {
		if since > b.endOffset {
			skip := int(since - b.endOffset)
			if skip < len(curStr) {
				sb.WriteString(curStr[skip:])
			}
		} else {
			sb.WriteString(curStr)
		}
	}

	text := sb.String()
	if maxBytes > 0 && len(text) > maxBytes {
		text = text[len(text)-maxBytes:]
	}
	return text, endCur
}

// Dump returns all retained cleaned text joined with '\n' (no trailing newline
// unless the input ended with one). Used by StripANSI.
func (b *vtBuffer) Dump() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var sb strings.Builder
	for _, l := range b.lines {
		sb.WriteString(l.text)
		sb.WriteByte('\n')
	}
	sb.WriteString(string(b.curLine))
	return sb.String()
}
