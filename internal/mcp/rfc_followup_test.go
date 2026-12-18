package mcp

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"ternterm/internal/device"
	"ternterm/internal/version"
)

// newSyntheticJob builds a job whose output the test writes directly, so job
// reads are deterministic and need no real process.
func newSyntheticJob(id string) *execJob {
	return &execJob{
		id:      id,
		target:  "local",
		command: "synthetic",
		stdout:  newJobBuffer(4 * 1024 * 1024),
		stderr:  newJobBuffer(4 * 1024 * 1024),
		doneCh:  make(chan struct{}),
		kind:    "background",
		status:  "running",
	}
}

func TestCLIJobFollowAndWaitDrainFinishedJob(t *testing.T) {
	mod, _, url, token := startTestMCP(t)
	baseURL := strings.TrimSuffix(url, "/mcp")

	// ~300 KB of output: several times the 64 KB per-read cap.
	var want strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&want, "line%05d xxxxxxxx\n", i)
	}
	for _, id := range []string{"job-follow-drain", "job-wait-drain"} {
		job := newSyntheticJob(id)
		mod.registerJob(job)
		_, _ = job.stdout.Write([]byte(want.String()))
		job.finish(0, false, nil)
	}

	run := func(args ...string) (int, string) {
		var outBuf, errBuf bytes.Buffer
		full := append([]string{"--url", baseURL, "--token", token}, args...)
		code := RunCLI(t.TempDir(), full, strings.NewReader(""), &outBuf, &errBuf)
		return code, outBuf.String()
	}

	if code, out := run("job", "follow", "job-follow-drain"); code != 0 || out != want.String() {
		t.Fatalf("job follow: code=%d got %d bytes, want %d", code, len(out), want.Len())
	}
	if code, out := run("job", "wait", "job-wait-drain"); code != 0 || out != want.String() {
		t.Fatalf("job wait: code=%d got %d bytes, want %d", code, len(out), want.Len())
	}
}

func TestJobReadWaitIgnoresHeldBackTail(t *testing.T) {
	m := &Module{}
	job := newSyntheticJob("job-tail")
	m.registerJob(job)
	// An unfinished CSI sequence is held back by readFrom, so there is nothing
	// deliverable: a read with a wait must actually wait, not return at once.
	_, _ = job.stdout.Write([]byte("\x1b["))

	start := time.Now()
	res, err := m.execJobTool(context.Background(), map[string]any{"action": "read", "jobId": "job-tail", "timeoutMs": 300})
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 250*time.Millisecond {
		t.Fatalf("read returned after %v; want it to wait for deliverable output", elapsed)
	}
	if s := strVal(res.(map[string]any)["stdout"]); s != "" {
		t.Fatalf("expected no output, got %q", s)
	}

	// Completing the sequence mid-wait wakes the reader with the text.
	go func() {
		time.Sleep(50 * time.Millisecond)
		_, _ = job.stdout.Write([]byte("31mred\n"))
	}()
	start = time.Now()
	res, err = m.execJobTool(context.Background(), map[string]any{"action": "read", "jobId": "job-tail", "timeoutMs": 2000, "fromLast": true})
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("read did not wake on new output (took %v)", elapsed)
	}
	if s := strVal(res.(map[string]any)["stdout"]); s != "red\n" {
		t.Fatalf("expected %q, got %q", "red\n", s)
	}
}

func TestTrailingFlagHintIsRunnable(t *testing.T) {
	srv, calls := newFakeAPIServer(t, func(tool string, args map[string]any) apiCallResponse {
		return apiCallResponse{OK: true, Data: map[string]any{"exitCode": 0}}
	})
	var outBuf, errBuf bytes.Buffer
	code := RunCLI(t.TempDir(), []string{"--url", srv.URL, "--token", "t", "exec", "local", "Write-Output hi", "--timeout", "5000"},
		strings.NewReader(""), &outBuf, &errBuf)
	if code != 2 || calls.Load() != 0 {
		t.Fatalf("expected exit 2 without server call, got code=%d calls=%d", code, calls.Load())
	}
	hint := errBuf.String()
	for _, want := range []string{
		`ternterm exec --timeout 5000 local "Write-Output hi"`,
		`ternterm exec local -- "Write-Output hi" --timeout 5000`,
	} {
		if !strings.Contains(hint, want) {
			t.Fatalf("hint missing %q:\n%s", want, hint)
		}
	}

	// Boolean flags take no value: the next token stays part of the command.
	errBuf.Reset()
	code = RunCLI(t.TempDir(), []string{"--url", srv.URL, "--token", "t", "exec", "local", "Write-Output hi", "--raw-ansi", "extra"},
		strings.NewReader(""), &outBuf, &errBuf)
	if code != 2 || !strings.Contains(errBuf.String(), `ternterm exec --raw-ansi local "Write-Output hi" extra`) {
		t.Fatalf("bool flag hint: code=%d\n%s", code, errBuf.String())
	}
}

func TestLooksMSYSMangledPathUsesRealRoots(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("MSYS path conversion only happens on Windows")
	}
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	t.Setenv("EXEPATH", `D:\tools\git\bin`)
	cases := []struct {
		in   string
		want bool
	}{
		{tmp, true},                      // bare "/tmp" has no trailing slash
		{tmp + `\build.log`, true},       // "/tmp/build.log"
		{tmp + `;` + tmp + `\b`, true},   // "/tmp:/tmp/b" path list
		{`D:/tools/git/etc/hosts`, true}, // non-default Git install via EXEPATH
		{`D:/tools/gitlab/x`, false},     // shares a prefix, different folder
		{tmp + `x\y`, false},             // sibling folder whose name starts with the temp folder's
		{`C:/Program Files/Git/usr/bin`, true},
		{`/home/user/file`, false},
	}
	for _, c := range cases {
		if got := looksMSYSMangledPath(c.in); got != c.want {
			t.Errorf("looksMSYSMangledPath(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// runLocal runs command through buildLocalCommand and returns exit code,
// stdout and stderr.
func runLocal(t *testing.T, command string) (int, string, string) {
	t.Helper()
	cmd, cleanup, err := buildLocalCommand(context.Background(), command, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	code := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run %q: %v", command, err)
		}
		code = ee.ExitCode()
	}
	return code, out.String(), errOut.String()
}

func TestWindowsLocalExecRunsUserScriptAsOwnFile(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only PowerShell script test")
	}
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)

	// "using" must be the first statement of a script; it fails if the user's
	// text is embedded inside a wrapper.
	code, out, errOut := runLocal(t, "using namespace System.IO\n[Path]::GetFileName('a/b.txt')")
	if code != 0 || strings.TrimSpace(out) != "b.txt" {
		t.Fatalf("using namespace: code=%d out=%q err=%q", code, out, errOut)
	}

	// Parse errors point at the user's own line (line 2 here), not a shifted one.
	code, _, errOut = runLocal(t, "Write-Output ok\nif (")
	if code != 1 || !strings.Contains(errOut, "script.ps1:2 ") {
		t.Fatalf("parse error line: code=%d err=%q", code, errOut)
	}

	// exit N returns N; an explicit exit 0 overrides an earlier native failure.
	if code, _, _ := runLocal(t, "exit 7"); code != 7 {
		t.Fatalf("exit 7: got %d", code)
	}
	if code, _, _ := runLocal(t, "cmd /c exit 3\nexit 0"); code != 0 {
		t.Fatalf("explicit exit 0: got %d", code)
	}

	// Every run removes its temp folder.
	if left, _ := filepath.Glob(filepath.Join(tmp, execTempPrefix+"*")); len(left) != 0 {
		t.Fatalf("temp scripts left behind: %v", left)
	}
}

func TestSweepStaleExecTemp(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-2 * time.Hour)
	mk := func(name string, isDir bool, mtime time.Time) string {
		p := filepath.Join(dir, name)
		if isDir {
			if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return p
	}
	staleDir := mk(execTempPrefix+"111", true, old)
	staleFile := mk(execTempPrefix+"222.ps1", false, old) // left by older builds
	freshDir := mk(execTempPrefix+"333", true, time.Now())
	otherFile := mk(execTempPrefix+"444.txt", false, old)
	unrelated := mk("someone-else", true, old)

	sweepStaleExecTemp(dir, time.Hour)

	for _, p := range []string{staleDir, staleFile} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s should have been swept", filepath.Base(p))
		}
	}
	for _, p := range []string{freshDir, otherFile, unrelated} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s should have been kept: %v", filepath.Base(p), err)
		}
	}
}

func TestStopRemovesTempScriptsOfRunningJobs(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("temp scripts are only used on Windows")
	}
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	mod, _, _, _ := startTestMCP(t)

	// A sync exec that auto-detaches keeps running after the call returns.
	res, err := mod.execSyncOrDetach(context.Background(), "local", "Start-Sleep -Seconds 30", "", 200, 0, false, false, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	if !boolVal(res.(map[string]any)["detached"]) {
		t.Fatalf("expected a detached job, got %v", res)
	}
	if err := mod.Stop(); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, execTempPrefix+"*")); len(left) != 0 {
		t.Fatalf("Stop left temp scripts behind: %v", left)
	}
}

// lockedBuffer is a bytes.Buffer safe to read while another goroutine writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestUTF8LineWriterFlushesIdlePartialLine(t *testing.T) {
	var dst lockedBuffer
	w := newUTF8LineWriter(&dst)
	waitFor := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for dst.String() != want {
			if time.Now().After(deadline) {
				t.Fatalf("got %q, want %q", dst.String(), want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// A prompt with no newline shows up once output pauses.
	_, _ = w.Write([]byte("Continue? [y/N] "))
	waitFor("Continue? [y/N] ")

	// Half of a UTF-8 character is held back until the rest arrives.
	zh := []byte("中")
	_, _ = w.Write(zh[:2])
	time.Sleep(3 * partialLineFlushDelay)
	if got := dst.String(); got != "Continue? [y/N] " {
		t.Fatalf("partial rune was flushed: %q", got)
	}
	_, _ = w.Write(append(zh[2:], '\n'))
	waitFor("Continue? [y/N] 中\n")

	// Big5 text (not valid UTF-8) waits for its newline and is decoded whole.
	big5 := []byte{0xa4, 0xa4, 0xa4, 0xe5} // "中文" in Big5
	_, _ = w.Write(big5)
	time.Sleep(3 * partialLineFlushDelay)
	if got := dst.String(); got != "Continue? [y/N] 中\n" {
		t.Fatalf("Big5 partial line was flushed: %q", got)
	}
	_ = w.Flush()
	waitFor("Continue? [y/N] 中\n中文")
}

func TestExecDescriptionNamesHostShell(t *testing.T) {
	if got := localShellNote("windows"); !strings.Contains(got, "PowerShell 5.1") {
		t.Fatalf("windows note = %q", got)
	}
	for _, goos := range []string{"linux", "darwin"} {
		if got := localShellNote(goos); !strings.Contains(got, "sh -c") || strings.Contains(got, "PowerShell") {
			t.Fatalf("%s note = %q", goos, got)
		}
	}
	// The live schema uses the note for the OS the server is running on.
	for _, tool := range (&Module{}).toolDefinitions() {
		if tool["name"] == "exec" {
			if desc := tool["description"].(string); !strings.Contains(desc, localShellNote(runtime.GOOS)) {
				t.Fatalf("exec description lacks host shell note: %q", desc)
			}
			return
		}
	}
	t.Fatal("exec tool not found")
}

func TestDiscoverDeviceNameNotRepeated(t *testing.T) {
	out := formatDiscoverResult(map[string]any{"devices": []device.Device{
		{ID: "5001216AW00018", Kind: device.KindADB, Name: "5001216AW00018", State: "device"},
		{ID: "R58M12345", Kind: device.KindADB, Name: "Pixel 7 (R58M12345)", State: "device"},
		{ID: "COM3", Kind: device.KindSerial, State: "unauthorized"},
	}})
	for _, want := range []string{
		"\n  5001216AW00018 adb\n",
		"\n  R58M12345 adb Pixel 7 (R58M12345)\n",
		"\n  COM3 serial state=unauthorized",
	} {
		if !strings.Contains(out+"\n", want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCLIWarnsOnceOnServerVersionMismatch(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		wantWarn     bool
	}{
		{"mismatch", "0.0.1", true},
		{"match", version.Current().Version, false},
		{"old server without header", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.header != "" {
					w.Header().Set(serverVersionHeader, tc.header)
				}
				_, _ = w.Write([]byte(`{"ok":true,"text":"x"}`))
			}))
			defer srv.Close()
			var warn bytes.Buffer
			c := &cliClient{endpoint: srv.URL, http: srv.Client(), warn: &warn}
			for i := 0; i < 2; i++ {
				if _, err := c.call("discover", nil); err != nil {
					t.Fatal(err)
				}
			}
			n := strings.Count(warn.String(), "does not match Ternterm")
			if tc.wantWarn && n != 1 || !tc.wantWarn && n != 0 {
				t.Fatalf("warnings = %d: %q", n, warn.String())
			}
		})
	}
}

func TestAPICallReportsServerVersion(t *testing.T) {
	m := &Module{}
	rec := httptest.NewRecorder()
	m.handleAPICall(rec, httptest.NewRequest(http.MethodPost, "/api/call", strings.NewReader(`not json`)))
	if got := rec.Header().Get(serverVersionHeader); got != version.Current().Version {
		t.Fatalf("%s = %q", serverVersionHeader, got)
	}
}
