package terminal

import (
	"strings"
	"testing"
)

func TestVTBufferColonSGRAndKeypadAndBEL(t *testing.T) {
	b := newVTBuffer(100, 64*1024)
	raw := "\x1b=\x1b[0;1;38:5:185mpi@dennispi\x1b[0;38:5:245m:~$ \x1b>cd or\b\bproject/c\x07\b\x07\x1b(B\n"
	b.Write([]byte(raw))
	lines := b.Tail(10)
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d: %q", len(lines), lines)
	}
	want := "pi@dennispi:~$ cd project/c"
	if lines[0] != want {
		t.Fatalf("got %q, want %q", lines[0], want)
	}
}

func TestVTBufferPromptOverwriteAndEraseLine(t *testing.T) {
	b := newVTBuffer(100, 64*1024)
	raw := "pi@dennispi:~$ old text\rpi@dennispi:~$ ls\x1b[K\n"
	b.Write([]byte(raw))
	lines := b.Tail(10)
	if len(lines) != 1 || lines[0] != "pi@dennispi:~$ ls" {
		t.Fatalf("unexpected lines: %q", lines)
	}

	b.Write([]byte("progress 10%\rprogress 50%\rprogress 100%\n"))
	lines = b.Tail(10)
	if len(lines) != 2 || lines[1] != "progress 100%" {
		t.Fatalf("expected progress overwrite, got %q", lines)
	}
}

func TestVTBufferSplitEscapeAcrossWrites(t *testing.T) {
	b := newVTBuffer(100, 64*1024)
	b.Write([]byte("hello \x1b[0;1;38:5:"))
	b.Write([]byte("185mworld\x1b[0m!"))
	got := b.CurrentLine()
	if got != "hello world!" {
		t.Fatalf("got %q, want %q", got, "hello world!")
	}
}

func TestVTBufferAltScreenTracking(t *testing.T) {
	b := newVTBuffer(100, 64*1024)
	if b.AltScreen() {
		t.Fatal("expected altScreen false initially")
	}
	b.Write([]byte("\x1b[?1049hinside less"))
	if !b.AltScreen() {
		t.Fatal("expected altScreen true after ?1049h")
	}
	b.Write([]byte("\x1b[?1049lback"))
	if b.AltScreen() {
		t.Fatal("expected altScreen false after ?1049l")
	}
}

func TestVTBufferCursorAndReadSince(t *testing.T) {
	b := newVTBuffer(100, 64*1024)
	b.Write([]byte("first\nsecond\n"))
	c1 := b.Cursor()
	b.Write([]byte("third\nfourth"))
	lines, _, next, trunc, cur := b.ReadSince(c1, 50, 32768)
	if trunc {
		t.Fatal("unexpected truncation")
	}
	if strings.Join(lines, "|") != "third|fourth" {
		t.Fatalf("unexpected incremental lines: %q", lines)
	}
	if next != b.Cursor() || cur != "fourth" {
		t.Fatalf("unexpected cursor/currentLine: next=%d cur=%q", next, cur)
	}
}
