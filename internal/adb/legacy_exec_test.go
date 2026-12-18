package adb

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"testing"
	"time"
)

var nonceRe = regexp.MustCompile(exitMarkerPrefix + `([0-9a-f]+)__`)

// startLegacyADB fakes an adb server whose one device ("old1") has no shell
// v2. With execOK it accepts "exec:" (Android 5-6); otherwise only the
// pty-backed "shell:" (Android 4). reply builds the device output for the
// wrapped command and the marker nonce found in it.
func startLegacyADB(t *testing.T, execOK bool, reply func(nonce string, pty bool) []string) (addr string, requests chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	requests = make(chan string, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					req, err := adbReadMsg(r)
					if err != nil {
						return
					}
					requests <- req
					refuse := func() { fmt.Fprintf(c, "FAIL%04x%s", len("closed"), "closed") }
					switch {
					case req == "host:transport:old1":
						io.WriteString(c, "OKAY")
						continue
					case strings.HasPrefix(req, "exec:") && execOK, strings.HasPrefix(req, "shell:"):
						io.WriteString(c, "OKAY")
						m := nonceRe.FindStringSubmatch(req)
						if m == nil {
							return
						}
						for _, chunk := range reply(m[1], strings.HasPrefix(req, "shell:")) {
							io.WriteString(c, chunk)
							time.Sleep(5 * time.Millisecond) // deliver as separate reads
						}
					default:
						refuse()
					}
					return
				}
			}(c)
		}
	}()
	return ln.Addr().String(), requests
}

func TestExecFallsBackToShellOnAndroid4(t *testing.T) {
	addr, reqs := startLegacyADB(t, false, func(nonce string, pty bool) []string {
		if !pty {
			t.Error("expected the pty-backed shell: service")
		}
		// A pty turns "\n" into "\r\n"; split the marker across reads.
		return []string{"hello\r\nerr\r\n\r\n__TERNTERM_", "EXIT_" + nonce + "__3\r\n"}
	})
	res, err := execV2Stream(context.Background(), addr, "old1", "echo hello; echo err >&2; exit 3", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "hello\nerr\n" || res.ExitCode != 3 || res.Stderr != "" {
		t.Fatalf("got stdout=%q exit=%d stderr=%q", res.Stdout, res.ExitCode, res.Stderr)
	}
	// The command ran inside the wrapper: stdin closed, stderr merged.
	var sawShell bool
	for len(reqs) > 0 {
		if r := <-reqs; strings.HasPrefix(r, "shell:") {
			sawShell = true
			if !strings.Contains(r, "( echo hello; echo err >&2; exit 3\n) </dev/null 2>&1") {
				t.Fatalf("unexpected wrapper: %q", r)
			}
		}
	}
	if !sawShell {
		t.Fatal("shell: was never requested")
	}
}

func TestExecUsesExecServiceOnAndroid5(t *testing.T) {
	addr, _ := startLegacyADB(t, true, func(nonce string, pty bool) []string {
		if pty {
			t.Error("expected exec:, got shell:")
		}
		// No pty: bytes arrive untouched, including a real "\r\n".
		return []string{"line\r\n", "\n" + exitMarkerPrefix + nonce + "__0\n"}
	})
	var streamed bytes.Buffer
	res, err := execV2Stream(context.Background(), addr, "old1", "cat crlf.txt", 0, &streamed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "line\r\n" || res.ExitCode != 0 || streamed.String() != "line\r\n" {
		t.Fatalf("got stdout=%q streamed=%q exit=%d", res.Stdout, streamed.String(), res.ExitCode)
	}
}

func TestLegacyExecRejectsOverlongCommand(t *testing.T) {
	addr, _ := startLegacyADB(t, false, func(string, bool) []string { return nil })
	_, err := execV2Stream(context.Background(), addr, "old1", strings.Repeat("x", legacyMaxRequest), 0, nil, nil)
	if !errors.Is(err, errLegacyCommandTooLong) {
		t.Fatalf("err = %v, want errLegacyCommandTooLong", err)
	}
}

func TestExitMarkerWriterAnySplit(t *testing.T) {
	marker := "\n" + exitMarkerPrefix + "abc__"
	stream := "out\n__TERNTERM_almost\n" + marker + "42\n"
	for split := 0; split <= len(stream); split++ {
		var dst bytes.Buffer
		w := &exitMarkerWriter{dst: &dst, marker: []byte(marker)}
		w.Write([]byte(stream[:split]))
		w.Write([]byte(stream[split:]))
		code, ok := w.finish()
		if !ok || code != 42 || dst.String() != "out\n__TERNTERM_almost\n" {
			t.Fatalf("split %d: code=%d ok=%v out=%q", split, code, ok, dst.String())
		}
	}
	// No marker (connection cut): everything is forwarded, no exit status.
	var dst bytes.Buffer
	w := &exitMarkerWriter{dst: &dst, marker: []byte(marker)}
	w.Write([]byte("partial\n__TERN"))
	if code, ok := w.finish(); ok || code != -1 || dst.String() != "partial\n__TERN" {
		t.Fatalf("no marker: code=%d ok=%v out=%q", code, ok, dst.String())
	}
}
