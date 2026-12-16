package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"ternterm/internal/config"
	"ternterm/internal/localshell"
	"ternterm/internal/terminal"
)

func TestSyncExecAutoDetachOnTimeout(t *testing.T) {
	_, _, url, token := startTestMCP(t)

	cmd := "printf 'before\\n'; sleep 1; printf 'after\\n'"
	if runtime.GOOS == "windows" {
		cmd = "Write-Output 'before'; [Console]::Out.Flush(); Start-Sleep -Milliseconds 1200; Write-Output 'after'"
	}

	resp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "local", "command": cmd, "timeoutMs": 300},
	})
	text := resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.HasPrefix(text, "timed out (") || !strings.Contains(text, "detached=job") {
		t.Fatalf("expected auto-detached timeout output, got:\n%s", text)
	}

	re := regexp.MustCompile(`detached=(job\d+)`)
	m := re.FindStringSubmatch(text)
	if len(m) != 2 {
		t.Fatalf("could not extract jobId from:\n%s", text)
	}
	jobID := m[1]

	// Wait for the detached job to finish and confirm it was NOT killed.
	waitResp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "exec_job",
		"arguments": map[string]any{"action": "wait", "jobId": jobID, "timeoutMs": 5000},
	})
	waitText := waitResp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(waitText, "status: done") || !strings.Contains(waitText, "exit: 0") || !strings.Contains(waitText, "after") {
		t.Fatalf("expected detached job to complete cleanly, got:\n%s", waitText)
	}
}

func TestCLIExecStdinAndFile(t *testing.T) {
	_, _, mcpURL, token := startTestMCP(t)
	cfgDir := t.TempDir()

	run := func(stdin string, args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		fullArgs := append([]string{"--url", mcpURL, "--token", token}, args...)
		code := RunCLI(cfgDir, fullArgs, strings.NewReader(stdin), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	script := "printf 'a \"quoted\" <tag> & >\\nline2\\n'\n"
	if runtime.GOOS == "windows" {
		script = "Write-Output 'a \"quoted\" <tag> & >'\r\nWrite-Output 'line2'\r\n"
	}

	// 1. --stdin
	code, out, errOut := run(script, "exec", "--stdin", "local")
	if code != 0 || !strings.Contains(out, `a "quoted" <tag> & >`) || !strings.Contains(out, "line2") {
		t.Fatalf("exec --stdin failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 2. '-' shorthand for stdin
	code, out, errOut = run(script, "exec", "local", "-")
	if code != 0 || !strings.Contains(out, `a "quoted" <tag> & >`) || !strings.Contains(out, "line2") {
		t.Fatalf("exec - failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 3. -f <file>
	scriptPath := filepath.Join(t.TempDir(), "test_script.txt")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run("", "exec", "-f", scriptPath, "local")
	if code != 0 || !strings.Contains(out, `a "quoted" <tag> & >`) || !strings.Contains(out, "line2") {
		t.Fatalf("exec -f failed: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestHeadTailTruncationAndANSIStripping(t *testing.T) {
	// Head+tail preserves beginning, omission marker, and ending error line.
	var sb strings.Builder
	sb.WriteString("HEADER_START\n")
	for i := 0; i < 100; i++ {
		sb.WriteString("middle log line 中文填充內容 0123456789\n")
	}
	sb.WriteString("FINAL_ERROR: build failed at main.go:42\n")

	got, trunc := truncateHeadTail(sb.String(), 400)
	if !trunc {
		t.Fatalf("expected truncation")
	}
	if !utf8.ValidString(got) {
		t.Fatalf("truncateHeadTail produced invalid UTF-8")
	}
	if !strings.Contains(got, "HEADER_START") {
		t.Fatalf("expected head preserved, got:\n%s", got)
	}
	if !strings.Contains(got, "... [omitted ") {
		t.Fatalf("expected omission marker, got:\n%s", got)
	}
	if !strings.Contains(got, "FINAL_ERROR: build failed at main.go:42") {
		t.Fatalf("expected tail preserved, got:\n%s", got)
	}

	// ANSI stripping by default, preserved when rawAnsi=true.
	raw := "\x1b[31mERROR\x1b[0m: something failed\n"
	cleaned := stripANSIIfNeeded(raw, false)
	if strings.Contains(cleaned, "\x1b[") || !strings.Contains(cleaned, "ERROR: something failed") {
		t.Fatalf("expected ANSI stripped, got %q", cleaned)
	}
	kept := stripANSIIfNeeded(raw, true)
	if kept != raw {
		t.Fatalf("expected raw ANSI preserved, got %q", kept)
	}
}

func TestActionableUnknownTargetError(t *testing.T) {
	dir := t.TempDir()
	store, err := config.OpenPath(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveSSHProfile(config.SSHProfile{
		ID:   "p-vmware",
		Name: "vmware",
		Host: "10.0.0.1",
		Port: 22,
		User: "rd",
	}); err != nil {
		t.Fatal(err)
	}
	terms := terminal.NewManager(noopEmit{})
	mod := New(Deps{
		ConfigDir: dir,
		Store:     store,
		Terms:     terms,
		Emit:      noopEmit{},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	mod.mu.Lock()
	mod.settings.Port = port
	mod.mu.Unlock()
	if err := mod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer mod.Stop()
	st := mod.Status()
	url := "http://" + st.ListenAddr + "/mcp"

	resp := rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "read_output",
		"arguments": map[string]any{"sessionId": "vmwar"},
	})
	resMap, _ := resp.Result.(map[string]any)
	isErr, _ := resMap["isError"].(bool)
	text := resMap["content"].([]any)[0].(map[string]any)["text"].(string)
	if !isErr || !strings.Contains(text, "available profiles: vmware") {
		t.Fatalf("expected actionable error listing available profiles, got isErr=%v text=%q", isErr, text)
	}
}

func TestReadOutputWaitIdleMs(t *testing.T) {
	_, terms, url, token := startTestMCP(t)
	be, peer := newPipePair()
	defer peer.Close()
	info := terms.Attach("serial", "COM4", "COM4", be)
	defer terms.Close(info.ID)

	cur, err := terms.Cursor(info.ID)
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		time.Sleep(30 * time.Millisecond)
		_, _ = peer.Write([]byte("booting...\r\n"))
		time.Sleep(40 * time.Millisecond)
		_, _ = peer.Write([]byte("ready> "))
	}()

	start := time.Now()
	resp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name": "read_output",
		"arguments": map[string]any{
			"sessionId":   info.ID,
			"sinceCursor": cur,
			"idleMs":      120,
			"timeoutMs":   3000,
		},
	})
	elapsed := time.Since(start)
	resMap, _ := resp.Result.(map[string]any)
	text := resMap["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "booting...") || !strings.Contains(text, "ready>") {
		t.Fatalf("expected idle wait output to contain both chunks, got:\n%s", text)
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("expected idle wait to return promptly after 120ms idle, took %v", elapsed)
	}

	// Also test via CLI JSON output to verify idleReached field.
	var out, errOut bytes.Buffer
	code := RunCLI(t.TempDir(), []string{"--url", url, "--token", token, "--json", "output", "--idle", "80", "--timeout", "1000", "--since", "0", info.ID}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("cli output --idle failed: code=%d err=%q", code, errOut.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, out.String())
	}
	if parsed["idleReached"] != true {
		t.Fatalf("expected idleReached=true, got %+v", parsed)
	}
}

func TestCLIGitBashMangledPathHint(t *testing.T) {
	_, _, mcpURL, token := startTestMCP(t)
	cfgDir := t.TempDir()

	var out, errOut bytes.Buffer
	code := RunCLI(cfgDir, []string{"--url", mcpURL, "--token", token, "download", "MAC", "C:/Program Files/Git/Users/rd/app", t.TempDir()}, strings.NewReader(""), &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "MSYS_NO_PATHCONV=1") {
		t.Fatalf("expected MSYS_NO_PATHCONV=1 hint, got code=%d err=%q", code, errOut.String())
	}

	// Local target must still allow Windows drive paths without error.
	if err := checkMSYSPathMangling("local", "C:/Program Files/Git/Users/rd/app"); err != nil {
		t.Fatalf("local target should not trigger MSYS check: %v", err)
	}
}

func TestDownloadOverwriteFolderAndFile(t *testing.T) {
	dir := t.TempDir()
	terms := terminal.NewManager(noopEmit{})
	localMod := localshell.New(terms, nil, noopEmit{})
	if err := localMod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer localMod.Stop()

	mod := New(Deps{
		ConfigDir: dir,
		Terms:     terms,
		Local:     localMod,
		Emit:      noopEmit{},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	mod.mu.Lock()
	mod.settings.Port = port
	mod.mu.Unlock()
	if err := mod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer mod.Stop()
	st := mod.Status()
	mcpURL := "http://" + st.ListenAddr + "/mcp"
	token := st.Token
	cfgDir := t.TempDir()

	// Create a source folder with a file.
	srcRoot := t.TempDir()
	srcDir := filepath.Join(srcRoot, "pkg")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "v.txt"), []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	dstRoot := t.TempDir()

	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		full := append([]string{"--url", mcpURL, "--token", token}, args...)
		code := RunCLI(cfgDir, full, strings.NewReader(""), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	// First download -> dstRoot/pkg
	code, out, errOut := run("download", "local", srcDir, dstRoot)
	if code != 0 {
		t.Fatalf("first download failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Update source file and download again with --overwrite.
	if err := os.WriteFile(filepath.Join(srcDir, "v.txt"), []byte("v2-updated"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run("download", "--overwrite", "local", srcDir, dstRoot)
	if code != 0 {
		t.Fatalf("overwrite download failed: code=%d out=%q err=%q", code, out, errOut)
	}
	got, err := os.ReadFile(filepath.Join(dstRoot, "pkg", "v.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "v2-updated" {
		t.Fatalf("expected overwritten content 'v2-updated', got %q", string(got))
	}
	if _, err := os.Stat(filepath.Join(dstRoot, "pkg (1)")); !os.IsNotExist(err) {
		t.Fatalf("expected no auto-renamed 'pkg (1)' folder when --overwrite is set")
	}
}
