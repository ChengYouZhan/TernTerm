package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func newFakeAPIServer(t *testing.T, handler func(tool string, args map[string]any) apiCallResponse) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req apiCallRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var args map[string]any
		_ = json.Unmarshal(req.Arguments, &args)
		resp := handler(req.Tool, args)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(marshalJSONNoEscape(resp, false))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestCLITrailingFlagsDetection(t *testing.T) {
	var gotCmd string
	srv, calls := newFakeAPIServer(t, func(tool string, args map[string]any) apiCallResponse {
		if tool == "exec" {
			gotCmd = strArg(args, "command")
			return apiCallResponse{
				OK:   true,
				Data: map[string]any{"exitCode": 0, "stdout": "ok\n"},
			}
		}
		return apiCallResponse{OK: true, Text: "ok"}
	})

	run := func(args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		full := append([]string{"--url", srv.URL, "--token", "t"}, args...)
		code := RunCLI(t.TempDir(), full, strings.NewReader(""), &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	// 1. Trailing --timeout after quoted command -> exit 2, server not called.
	code, _, errOut := run("exec", "local", "Write-Output hi", "--timeout", "5000")
	if code != 2 || !strings.Contains(errOut, `"--timeout"`) || calls.Load() != 0 {
		t.Fatalf("expected exit 2 without server call, got code=%d calls=%d err=%q", code, calls.Load(), errOut)
	}

	// 2. Trailing --enter after quoted send text -> exit 2, server not called.
	code, _, errOut = run("send", "vmware", "echo hi", "--enter")
	if code != 2 || !strings.Contains(errOut, `"--enter"`) || calls.Load() != 0 {
		t.Fatalf("expected send exit 2 without server call, got code=%d calls=%d err=%q", code, calls.Load(), errOut)
	}

	// 3. Explicit -- escape hatch allows literal flags.
	code, _, errOut = run("exec", "local", "--", "Write-Output hi", "--timeout", "5000")
	if code != 0 || errOut != "" || !strings.Contains(gotCmd, "--timeout") {
		t.Fatalf("expected -- escape hatch to succeed, got code=%d cmd=%q err=%q", code, gotCmd, errOut)
	}

	// 4. Multi-token unquoted command with remote flags passes through untouched.
	code, _, errOut = run("exec", "vmware", "grep", "-b", "foo")
	if code != 0 || errOut != "" || gotCmd != "grep -b foo" {
		t.Fatalf("expected unquoted grep -b foo to pass, got code=%d cmd=%q err=%q", code, gotCmd, errOut)
	}
}

func TestCLIExitCodesConsistent(t *testing.T) {
	srv, _ := newFakeAPIServer(t, func(tool string, args map[string]any) apiCallResponse {
		switch tool {
		case "exec":
			switch strArg(args, "command") {
			case "fail3":
				return apiCallResponse{OK: true, Data: map[string]any{"exitCode": 3, "stderr": "bad\n"}}
			case "detached":
				return apiCallResponse{OK: true, Data: map[string]any{"exitCode": -1, "detached": true, "jobId": "job9"}}
			}
		case "exec_job":
			switch strArg(args, "jobId") {
			case "still-running":
				return apiCallResponse{OK: true, Data: map[string]any{"jobId": "still-running", "status": "running", "done": false}}
			case "killed-job":
				return apiCallResponse{OK: true, Data: map[string]any{"jobId": "killed-job", "status": "killed", "done": true, "exitCode": -1}}
			case "failed-job":
				return apiCallResponse{OK: true, Data: map[string]any{"jobId": "failed-job", "status": "done", "done": true, "exitCode": 7}}
			}
		}
		return apiCallResponse{OK: true, Data: map[string]any{"exitCode": 0}}
	})

	run := func(args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		full := append([]string{"--url", srv.URL, "--token", "t"}, args...)
		code := RunCLI(t.TempDir(), full, strings.NewReader(""), &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	if code, out, _ := run("--json", "exec", "local", "fail3"); code != 3 || !strings.Contains(out, `"exitCode": 3`) {
		t.Fatalf("--json exec fail3: code=%d out=%q", code, out)
	}
	if code, _, _ := run("--json", "exec", "local", "detached"); code != 124 {
		t.Fatalf("--json exec detached: code=%d, want 124", code)
	}
	if code, _, errOut := run("job", "wait", "still-running"); code != 124 || !strings.Contains(errOut, "still running") {
		t.Fatalf("job wait still-running: code=%d err=%q", code, errOut)
	}
	if code, out, _ := run("--json", "job", "wait", "still-running"); code != 124 || !strings.Contains(out, `"done": false`) {
		t.Fatalf("--json job wait still-running: code=%d out=%q", code, out)
	}
	if code, _, _ := run("--json", "job", "wait", "killed-job"); code != 137 {
		t.Fatalf("--json job wait killed-job: code=%d, want 137", code)
	}
	if code, _, _ := run("--json", "job", "wait", "failed-job"); code != 7 {
		t.Fatalf("--json job wait failed-job: code=%d, want 7", code)
	}
}

func TestWindowsLocalExecTempScript(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only PowerShell temp script test")
	}
	_, _, url, token := startTestMCP(t)

	execLocal := func(cmd string) (int, string, string) {
		t.Helper()
		var outBuf, errBuf bytes.Buffer
		baseURL := strings.TrimSuffix(url, "/mcp")
		code := RunCLI(t.TempDir(), []string{"--url", baseURL, "--token", token, "exec", "local", cmd}, strings.NewReader(""), &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	// C1: native program exit code propagates via $LASTEXITCODE.
	if code, _, _ := execLocal("cmd /c exit 5"); code != 5 {
		t.Fatalf("cmd /c exit 5: got exit %d, want 5", code)
	}

	// C2: terminating error prints clean message without wrapper or CategoryInfo noise.
	code, _, errOut := execLocal(`throw "boom-clean"`)
	if code != 1 || strings.TrimSpace(errOut) != "boom-clean" {
		t.Fatalf("throw boom-clean: code=%d stderr=%q", code, errOut)
	}

	// C5: >60 KB script executes without Windows command-line length failure.
	bigScript := strings.Repeat("# padding line for large script test\n", 1700) + "Write-Output 'BIG_OK_測試'\n"
	if len(bigScript) < 60*1024 {
		t.Fatalf("test script too small: %d bytes", len(bigScript))
	}
	code, out, errOut := execLocal(bigScript)
	if code != 0 || !strings.Contains(out, "BIG_OK_測試") {
		t.Fatalf("60KB script failed: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestCLIQuotingMSYSAndCRLF(t *testing.T) {
	var gotCmd string
	srv, calls := newFakeAPIServer(t, func(tool string, args map[string]any) apiCallResponse {
		gotCmd = strArg(args, "command")
		return apiCallResponse{OK: true, Data: map[string]any{"exitCode": 0}}
	})

	run := func(stdin string, args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		full := append([]string{"--url", srv.URL, "--token", "t"}, args...)
		code := RunCLI(t.TempDir(), full, strings.NewReader(stdin), &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	// C6: multi-token command quotes args with spaces, preserves operators like |.
	code, _, errOut := run("", "exec", "vmware", "ls", "my dir", "|", "grep", "x")
	if code != 0 || errOut != "" || gotCmd != "ls 'my dir' | grep x" {
		t.Fatalf("C6 quoting: code=%d cmd=%q err=%q", code, gotCmd, errOut)
	}

	// C7: MSYS mangling rejected for remote targets when MSYSTEM is set.
	t.Setenv("MSYSTEM", "MINGW64")
	before := calls.Load()
	code, _, errOut = run("", "exec", "vmware", "rm", "-rf", "C:/Program Files/Git/tmp/x")
	if code != 2 || calls.Load() != before || !strings.Contains(errOut, "MSYS_NO_PATHCONV=1") {
		t.Fatalf("C7 remote MSYS: code=%d calls=%d err=%q", code, calls.Load()-before, errOut)
	}
	// C7: local target warns instead of failing.
	code, _, errOut = run("", "exec", "local", "Write-Output", "C:/Program Files/Git/etc/hosts")
	if code != 0 || !strings.Contains(errOut, "warning:") {
		t.Fatalf("C7 local MSYS warning: code=%d err=%q", code, errOut)
	}
	t.Setenv("MSYSTEM", "")

	// C8: --stdin normalizes CRLF -> LF for remote targets, unless --keep-crlf is set.
	code, _, errOut = run("echo a\r\necho b\r\n", "exec", "--stdin", "vmware")
	if code != 0 || errOut != "" || gotCmd != "echo a\necho b\n" {
		t.Fatalf("C8 CRLF normalize: code=%d cmd=%q err=%q", code, gotCmd, errOut)
	}
	code, _, errOut = run("echo a\r\necho b\r\n", "exec", "--stdin", "--keep-crlf", "vmware")
	if code != 0 || errOut != "" || gotCmd != "echo a\r\necho b\r\n" {
		t.Fatalf("C8 --keep-crlf: code=%d cmd=%q err=%q", code, gotCmd, errOut)
	}
	// Local target preserves CRLF.
	code, _, errOut = run("echo a\r\n", "exec", "--stdin", "local")
	if code != 0 || gotCmd != "echo a\r\n" {
		t.Fatalf("C8 local CRLF: code=%d cmd=%q", code, gotCmd)
	}
}

func TestCLILocalRelativePathsAndServerValidation(t *testing.T) {
	var lastArgs map[string]any
	srv, _ := newFakeAPIServer(t, func(tool string, args map[string]any) apiCallResponse {
		lastArgs = args
		if tool == "exec" {
			return apiCallResponse{OK: true, Data: map[string]any{"exitCode": 0}}
		}
		return apiCallResponse{OK: true, Text: "ok"}
	})

	workDir := t.TempDir()
	// Resolve symlinks if any (e.g. macOS /var -> /private/var).
	if eval, err := filepath.EvalSymlinks(workDir); err == nil {
		workDir = eval
	}
	t.Chdir(workDir)

	run := func(args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		full := append([]string{"--url", srv.URL, "--token", "t"}, args...)
		code := RunCLI(t.TempDir(), full, strings.NewReader(""), &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	if code, _, errOut := run("ls", "local", "."); code != 0 || strArg(lastArgs, "path") != workDir {
		t.Fatalf("ls local .: code=%d path=%q want=%q err=%q", code, strArg(lastArgs, "path"), workDir, errOut)
	}
	if code, _, errOut := run("read", "local", "a.txt"); code != 0 || strArg(lastArgs, "path") != filepath.Join(workDir, "a.txt") {
		t.Fatalf("read local a.txt: code=%d path=%q err=%q", code, strArg(lastArgs, "path"), errOut)
	}
	if code, _, errOut := run("exec", "local", "x"); code != 0 || strArg(lastArgs, "cwd") != workDir {
		t.Fatalf("exec local x: code=%d cwd=%q want=%q err=%q", code, strArg(lastArgs, "cwd"), workDir, errOut)
	}
	if code, _, errOut := run("exec", "--cwd", workDir, "vmware", "x"); code != 2 || !strings.Contains(errOut, "--cwd") {
		t.Fatalf("exec --cwd on non-local: code=%d err=%q", code, errOut)
	}

	// Server-side MCP fs_op rejects relative local paths.
	if err := requireAbsLocalPath("relative/path.txt", false); err == nil {
		t.Fatal("expected requireAbsLocalPath to reject relative path")
	}
	if err := requireAbsLocalPath(workDir, false); err != nil {
		t.Fatalf("expected absolute path to pass: %v", err)
	}
}

func TestJobListFiltersSyncExec(t *testing.T) {
	_, _, url, token := startTestMCP(t)

	callText := func(name string, args map[string]any) string {
		t.Helper()
		resp := rpcCall(t, url, token, "tools/call", map[string]any{"name": name, "arguments": args})
		resMap := resp.Result.(map[string]any)
		if resMap["isError"] == true {
			t.Fatalf("%s failed: %+v", name, resMap)
		}
		return resMap["content"].([]any)[0].(map[string]any)["text"].(string)
	}

	// 1. Completed sync exec must not appear in exec_job list.
	okCmd := "echo sync-done"
	if runtime.GOOS == "windows" {
		okCmd = "Write-Output sync-done"
	}
	_ = callText("exec", map[string]any{"target": "local", "command": okCmd})
	listed := callText("exec_job", map[string]any{"action": "list"})
	if !strings.Contains(listed, "No background jobs") {
		t.Fatalf("expected sync exec to be absent from job list, got: %q", listed)
	}

	// 2. Sync exec that auto-detaches on timeout MUST appear in exec_job list.
	sleepCmd := "sleep 2"
	if runtime.GOOS == "windows" {
		sleepCmd = "Start-Sleep -Seconds 2"
	}
	det := callText("exec", map[string]any{"target": "local", "command": sleepCmd, "timeoutMs": 100})
	if !strings.Contains(det, "detached=job") {
		t.Fatalf("expected detached job, got: %q", det)
	}
	listed = callText("exec_job", map[string]any{"action": "list"})
	if strings.Contains(listed, "No background jobs") || !strings.Contains(listed, "job") {
		t.Fatalf("expected detached job in list, got: %q", listed)
	}
}

func TestJobBufferBoundaryAlignment(t *testing.T) {
	// 1. Multi-byte UTF-8 rune ("中" = 3 bytes) must not be split across maxBytes=4.
	buf := newJobBuffer(1024)
	_, _ = buf.Write([]byte("ab中文")) // 2 + 3 + 3 = 8 bytes
	c1, next1, _, _, _ := buf.readFrom(0, 4, true)
	if c1 != "ab" || next1 != 2 {
		t.Fatalf("utf8 chunk1: got %q next=%d, want %q next=2", c1, next1, "ab")
	}
	c2, next2, _, _, _ := buf.readFrom(next1, 4, true)
	if c2 != "中" || next2 != 5 {
		t.Fatalf("utf8 chunk2: got %q next=%d, want %q next=5", c2, next2, "中")
	}
	c3, next3, _, _, _ := buf.readFrom(next2, 4, true)
	if c3 != "文" || next3 != 8 {
		t.Fatalf("utf8 chunk3: got %q next=%d, want %q next=8", c3, next3, "文")
	}

	// 2. Split ANSI escape sequence across two writes while running leaves no ESC residue.
	ansiBuf := newJobBuffer(1024)
	_, _ = ansiBuf.Write([]byte("hi\x1b[31"))
	a1, anext1, _, _, _ := ansiBuf.readFrom(0, 64, false)
	if a1 != "hi" || anext1 != 2 {
		t.Fatalf("ansi chunk1: got %q next=%d, want %q next=2", a1, anext1, "hi")
	}
	_, _ = ansiBuf.Write([]byte("mred\x1b[0m"))
	a2, _, _, _, _ := ansiBuf.readFrom(anext1, 64, true)
	cleaned := stripANSIIfNeeded(a2, false)
	if cleaned != "red" || strings.Contains(cleaned, "\x1b") {
		t.Fatalf("ansi chunk2 cleaned: got %q, want %q", cleaned, "red")
	}
}

func TestJobFromLastResume(t *testing.T) {
	mod, _, url, token := startTestMCP(t)
	baseURL := strings.TrimSuffix(url, "/mcp")

	// Register a synthetic running job so we control writes deterministically.
	job := &execJob{
		id:        "job-resume",
		target:    "local",
		command:   "stream",
		stdout:    newJobBuffer(1024),
		stderr:    newJobBuffer(1024),
		doneCh:    make(chan struct{}),
		kind:      "background",
		status:    "running",
	}
	mod.registerJob(job)
	_, _ = job.stdout.Write([]byte("part1\n"))

	run := func(args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		full := append([]string{"--url", baseURL, "--token", token}, args...)
		code := RunCLI(t.TempDir(), full, strings.NewReader(""), &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	// 1. First CLI job read sees part1.
	code, out1, _ := run("job", "read", "job-resume")
	if code != 0 || !strings.Contains(out1, "part1") {
		t.Fatalf("first read: code=%d out=%q", code, out1)
	}

	// 2. Write part2 and finish job; CLI job wait resumes from last offset (no duplicate part1).
	_, _ = job.stdout.Write([]byte("part2\n"))
	job.finish(0, false, nil)
	code, out2, _ := run("job", "wait", "job-resume")
	if code != 0 || strings.Contains(out2, "part1") || strings.TrimSpace(out2) != "part2" {
		t.Fatalf("resumed wait: code=%d out=%q (want only part2)", code, out2)
	}

	// 3. --from-start reads everything from byte 0 again.
	code, outAll, _ := run("job", "wait", "--from-start", "job-resume")
	if code != 0 || !strings.Contains(outAll, "part1") || !strings.Contains(outAll, "part2") {
		t.Fatalf("--from-start wait: code=%d out=%q", code, outAll)
	}
}

func TestCLIJobFollowAndTimeoutClampNotice(t *testing.T) {
	step := 0
	srv, _ := newFakeAPIServer(t, func(tool string, args map[string]any) apiCallResponse {
		switch tool {
		case "exec_job":
			step++
			if step == 1 {
				return apiCallResponse{OK: true, Data: map[string]any{
					"jobId": "j1", "status": "running", "done": false, "stdout": "chunk1\n",
				}}
			}
			return apiCallResponse{OK: true, Data: map[string]any{
				"jobId": "j1", "status": "done", "done": true, "exitCode": 9, "stdout": "chunk2\n", "stderr": "warn\n",
			}}
		case "exec":
			return apiCallResponse{OK: true, Data: map[string]any{
				"exitCode": 0, "stdout": "ok\n", "timeoutClampedMs": 300000,
			}}
		}
		return apiCallResponse{OK: true}
	})

	run := func(args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		full := append([]string{"--url", srv.URL, "--token", "t"}, args...)
		code := RunCLI(t.TempDir(), full, strings.NewReader(""), &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	// A3c: job follow streams chunks and returns remote exit code.
	code, out, errOut := run("job", "follow", "j1")
	if code != 9 || out != "chunk1\nchunk2\n" || errOut != "warn\n" {
		t.Fatalf("job follow: code=%d out=%q err=%q", code, out, errOut)
	}

	// C10: timeout clamped notice printed to stderr.
	code, out, errOut = run("exec", "--timeout", "999999", "local", "echo hi")
	if code != 0 || out != "ok\n" || !strings.Contains(errOut, "capped at 300000ms") {
		t.Fatalf("timeout clamp: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestToolDefinitionsAndInstructionsBudget(t *testing.T) {
	mod, _, _, _ := startTestMCP(t)
	rawTools := marshalJSONNoEscape(map[string]any{"tools": mod.toolDefinitions()}, false)
	if len(rawTools) > 6000 {
		t.Fatalf("tools/list JSON too large: %d chars (budget <= 6000)", len(rawTools))
	}
	inst := agentInstructions()
	if len(inst) > 1600 {
		t.Fatalf("instructions too large: %d chars (budget <= 1600)", len(inst))
	}
	t.Logf("MCP schema budget: tools/list=%d chars (<=6000), instructions=%d chars (<=1600)", len(rawTools), len(inst))
}
