package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
