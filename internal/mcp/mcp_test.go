package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/text/encoding/traditionalchinese"

	"ternterm/internal/config"
	"ternterm/internal/device"
	"ternterm/internal/sftpfs"
	"ternterm/internal/sshterm"
	"ternterm/internal/terminal"
	"ternterm/internal/testsshd"
	"ternterm/internal/version"
)

type noopEmit struct{}

func (noopEmit) Emit(string, ...any) {}

type pipeBackend struct{ net.Conn }

func (p *pipeBackend) Resize(int, int) error { return nil }
func (p *pipeBackend) Wait() error           { return nil }

func newPipePair() (*pipeBackend, net.Conn) {
	a, b := net.Pipe()
	return &pipeBackend{Conn: a}, b
}

func startTestMCP(t *testing.T) (*Module, *terminal.Manager, string, string) {
	t.Helper()
	dir := t.TempDir()
	terms := terminal.NewManager(noopEmit{})
	devs := device.NewRegistry(noopEmit{})
	mod := New(Deps{
		ConfigDir: dir,
		Terms:     terms,
		Devices:   devs,
		Emit:      noopEmit{},
	})
	// Pick a free ephemeral port so tests never collide with a running Ternterm.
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
	t.Cleanup(func() { _ = mod.Stop() })
	st := mod.Status()
	return mod, terms, "http://" + st.ListenAddr + "/mcp", st.Token
}

func rpcCall(t *testing.T, url, token, method string, params any) rpcResponse {
	t.Helper()
	pBytes, _ := json.Marshal(params)
	body, _ := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  method,
		Params:  pBytes,
	})
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("RPC %s failed: %v", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("RPC %s status = %d", method, resp.StatusCode)
	}
	var out rpcResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode RPC %s: %v", method, err)
	}
	return out
}

func TestInitializeAndResources(t *testing.T) {
	mod, _, url, token := startTestMCP(t)
	if mod.DefaultEnabled() {
		t.Fatalf("expected MCP module to be disabled by default")
	}

	resp := rpcCall(t, url, token, "initialize", map[string]any{
		"clientInfo": map[string]string{"name": "Antigravity Test"},
	})
	if resp.Error != nil {
		t.Fatalf("initialize error: %+v", resp.Error)
	}
	resMap := resp.Result.(map[string]any)
	if !strings.Contains(resMap["instructions"].(string), "Ternterm MCP Server") {
		t.Fatalf("missing agent instructions in initialize response")
	}

	toolsResp := rpcCall(t, url, token, "tools/list", map[string]any{})
	tools := toolsResp.Result.(map[string]any)["tools"].([]any)
	if len(tools) != 12 {
		t.Fatalf("expected 12 tools when all modules enabled, got %d tools", len(tools))
	}

	resRead := rpcCall(t, url, token, "resources/read", map[string]any{"uri": "ternterm://instructions"})
	if resRead.Error != nil {
		t.Fatalf("resources/read error: %+v", resRead.Error)
	}
}

// The reported server version must follow the build, not a hardcoded string.
func TestInitializeReportsAppVersion(t *testing.T) {
	old := version.Version
	version.Version = "9.8.7-test"
	t.Cleanup(func() { version.Version = old })

	_, _, url, token := startTestMCP(t)
	resp := rpcCall(t, url, token, "initialize", map[string]any{})
	if resp.Error != nil {
		t.Fatalf("initialize error: %+v", resp.Error)
	}
	info := resp.Result.(map[string]any)["serverInfo"].(map[string]any)
	if info["version"] != "9.8.7-test" {
		t.Fatalf("serverInfo.version = %v, want 9.8.7-test", info["version"])
	}
}

func TestAgentInstructionsToolsExist(t *testing.T) {
	_, _, url, token := startTestMCP(t)

	initResp := rpcCall(t, url, token, "initialize", map[string]any{
		"clientInfo": map[string]string{"name": "Antigravity Test"},
	})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	instructions := initResp.Result.(map[string]any)["instructions"].(string)

	toolsResp := rpcCall(t, url, token, "tools/list", map[string]any{})
	if toolsResp.Error != nil {
		t.Fatalf("tools/list error: %+v", toolsResp.Error)
	}
	tools := toolsResp.Result.(map[string]any)["tools"].([]any)
	toolSet := make(map[string]bool, len(tools))
	for _, raw := range tools {
		name := raw.(map[string]any)["name"].(string)
		toolSet[name] = true
	}

	expectedTools := []string{
		"discover", "open_session", "close_session", "exec", "exec_job",
		"send_input", "read_output", "fs_op", "fs_transfer",
		"ssh_forward", "script", "sysmon_sample",
	}
	if len(toolSet) != len(expectedTools) {
		t.Fatalf("expected %d tools in tools/list, got %d: %+v", len(expectedTools), len(toolSet), toolSet)
	}
	for _, name := range expectedTools {
		if !toolSet[name] {
			t.Errorf("expected tool %q in tools/list", name)
		}
	}

	re := regexp.MustCompile("`([a-z][a-z0-9_]*)`")
	matches := re.FindAllStringSubmatch(instructions, -1)
	if len(matches) < 6 {
		t.Fatalf("expected at least 6 backticked tool names in instructions, got %d", len(matches))
	}
	for _, m := range matches {
		name := m[1]
		if !toolSet[name] {
			t.Errorf("instructions references unknown tool %q (not in tools/list)", name)
		}
	}
}

func TestDynamicToolFilteringByModule(t *testing.T) {
	dir := t.TempDir()
	enabled := map[string]bool{
		"sshfwd":  false,
		"scripts": false,
		"sysmon":  false,
	}
	mod := New(Deps{
		ConfigDir:       dir,
		Terms:           terminal.NewManager(noopEmit{}),
		Devices:         device.NewRegistry(noopEmit{}),
		Emit:            noopEmit{},
		IsModuleEnabled: func(id string) bool { return enabled[id] },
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
	t.Cleanup(func() { _ = mod.Stop() })
	st := mod.Status()
	url := "http://" + st.ListenAddr + "/mcp"

	toolsResp := rpcCall(t, url, st.Token, "tools/list", map[string]any{})
	if toolsResp.Error != nil {
		t.Fatalf("tools/list error: %+v", toolsResp.Error)
	}
	tools := toolsResp.Result.(map[string]any)["tools"].([]any)
	if len(tools) != 9 {
		t.Fatalf("expected 9 core tools when sshfwd/scripts/sysmon disabled, got %d", len(tools))
	}
	coreSet := make(map[string]bool, len(tools))
	for _, raw := range tools {
		coreSet[raw.(map[string]any)["name"].(string)] = true
	}
	for _, adv := range []string{"ssh_forward", "script", "sysmon_sample"} {
		if coreSet[adv] {
			t.Errorf("expected disabled module tool %q to be absent from tools/list", adv)
		}
	}

	// Enable sshfwd and scripts dynamically -> 10 tools.
	enabled["sshfwd"] = true
	enabled["scripts"] = true
	toolsResp = rpcCall(t, url, st.Token, "tools/list", map[string]any{})
	tools = toolsResp.Result.(map[string]any)["tools"].([]any)
	if len(tools) != 11 {
		t.Fatalf("expected 11 tools after enabling sshfwd and scripts, got %d", len(tools))
	}
}

func TestPolicyPerAction(t *testing.T) {
	if isMutatingTool("fs_op", map[string]any{"action": "list"}) {
		t.Error("expected fs_op(list) to be non-mutating")
	}
	if isMutatingTool("fs_op", map[string]any{"action": "read"}) {
		t.Error("expected fs_op(read) to be non-mutating")
	}
	if !isMutatingTool("fs_op", map[string]any{"action": "write"}) {
		t.Error("expected fs_op(write) to be mutating")
	}
	if !isMutatingTool("fs_op", map[string]any{"action": "remove"}) {
		t.Error("expected fs_op(remove) to be mutating")
	}
	if isMutatingTool("ssh_forward", map[string]any{"action": "list"}) {
		t.Error("expected ssh_forward(list) to be non-mutating")
	}
	if !isMutatingTool("ssh_forward", map[string]any{"action": "add"}) {
		t.Error("expected ssh_forward(add) to be mutating")
	}
	if isMutatingTool("script", map[string]any{"action": "list"}) {
		t.Error("expected script(list) to be non-mutating")
	}
	if !isMutatingTool("script", map[string]any{"action": "run"}) {
		t.Error("expected script(run) to be mutating")
	}

	if sens, _ := classifySensitive("fs_op", map[string]any{"action": "remove", "path": "/tmp/a"}, "", nil); !sens {
		t.Error("expected fs_op(remove) to be sensitive")
	}
	if sens, _ := classifySensitive("send_input", map[string]any{"hex": "AA 55 01"}, "", nil); !sens {
		t.Error("expected send_input(hex) to be sensitive")
	}
	if sens, _ := classifySensitive("fs_transfer", map[string]any{"direction": "upload", "remotePath": "/etc/hosts"}, "", nil); !sens {
		t.Error("expected fs_transfer(upload, /etc/hosts) to be sensitive")
	}
	if sens, _ := classifySensitive("fs_transfer", map[string]any{"direction": "download", "remotePath": "/etc/hosts"}, "", nil); sens {
		t.Error("expected fs_transfer(download, /etc/hosts) not to be sensitive")
	}
}

func TestSemiAutoSensitiveApprovalCustomAndDeny(t *testing.T) {
	mod, terms, url, token := startTestMCP(t)
	be, peer := newPipePair()
	defer peer.Close()
	info := terms.Attach("ssh", "prod-api", "root@prod-api:22", be)

	// Verify default mode is semi-auto.
	if mod.Status().Mode != ModeSemiAuto {
		t.Fatalf("expected default mode semi-auto, got %q", mod.Status().Mode)
	}

	// 1. Normal command runs automatically in semi-auto mode.
	gotCh := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		n, _ := peer.Read(buf)
		gotCh <- string(buf[:n])
	}()
	resp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "send_input",
		"arguments": map[string]any{"sessionId": info.ID, "text": "uname -a\r"},
	})
	if resp.Error != nil {
		t.Fatalf("normal send_input error: %+v", resp.Error)
	}
	if s := <-gotCh; s != "uname -a\r" {
		t.Fatalf("expected 'uname -a\\r', got %q", s)
	}

	// Verify activity tracker recorded the session and command!
	act := mod.Activity()
	if len(act.Sessions) != 1 || act.Sessions[0].CommandCount != 1 || act.Sessions[0].LastCommand != "uname -a" {
		t.Fatalf("unexpected tracked sessions: %+v", act.Sessions)
	}

	// 2. Sensitive command ("rm -rf /tmp/foo") pauses for approval; test "custom" alternative feedback!
	resCh := make(chan rpcResponse, 1)
	go func() {
		resCh <- rpcCall(t, url, token, "tools/call", map[string]any{
			"name":      "send_input",
			"arguments": map[string]any{"sessionId": info.ID, "text": "rm -rf /tmp/foo\r"},
		})
	}()

	// Wait for pending approval to appear.
	var pendingID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		act = mod.Activity()
		if len(act.Pending) == 1 {
			pendingID = act.Pending[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatalf("expected sensitive command to create a pending approval")
	}
	if err := mod.ResolveApproval(pendingID, DecisionCustom, "List /tmp/foo first instead of deleting"); err != nil {
		t.Fatal(err)
	}
	customResp := <-resCh
	content := customResp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(content, "List /tmp/foo first instead of deleting") {
		t.Fatalf("expected custom user instruction in tool response, got %q", content)
	}

	// 3. Switch to manual mode: even "ls" requires approval; test approve!
	if err := mod.SetMode(ModeManual); err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 64)
		n, _ := peer.Read(buf)
		gotCh <- string(buf[:n])
	}()
	go func() {
		resCh <- rpcCall(t, url, token, "tools/call", map[string]any{
			"name":      "send_input",
			"arguments": map[string]any{"sessionId": info.ID, "text": "ls\r"},
		})
	}()
	pendingID = ""
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		act = mod.Activity()
		if len(act.Pending) == 1 {
			pendingID = act.Pending[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatalf("expected manual mode to require approval for 'ls'")
	}
	_ = mod.ResolveApproval(pendingID, DecisionApprove, "")
	<-resCh
	if s := <-gotCh; s != "ls\r" {
		t.Fatalf("expected approved 'ls\\r', got %q", s)
	}

	// 4. Full-auto mode + Kill Switch (SetPaused): blocked when paused!
	_ = mod.SetMode(ModeFullAuto)
	mod.SetPaused(true)
	pausedResp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "send_input",
		"arguments": map[string]any{"sessionId": info.ID, "text": "sudo reboot\r"},
	})
	if pausedResp.Result.(map[string]any)["isError"] != true {
		t.Fatalf("expected Kill Switch to block send_input, got %+v", pausedResp.Result)
	}

	// Verify read_output works even while paused.
	_, _ = io.WriteString(peer, "hello-world\r\n")
	time.Sleep(30 * time.Millisecond)
	readResp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "read_output",
		"arguments": map[string]any{"sessionId": info.ID, "lines": 10},
	})
	if readResp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("expected read_output to succeed while paused: %+v", readResp.Result)
	}
}

func TestCursorRaceFreeWaitAndIncrementalRead(t *testing.T) {
	_, terms, url, token := startTestMCP(t)
	be, peer := newPipePair()
	defer peer.Close()
	info := terms.Attach("ssh", "pi", "pi@pi:22", be)

	// Drain peer writes so send_input never blocks on net.Pipe.
	go func() {
		buf := make([]byte, 1024)
		for {
			if _, err := peer.Read(buf); err != nil {
				return
			}
		}
	}()

	// Seed history before our command.
	_, _ = io.WriteString(peer, "history-line\r\n")
	time.Sleep(25 * time.Millisecond)

	// 1. send_input returns pre-write cursor.
	sendResp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "send_input",
		"arguments": map[string]any{"sessionId": info.ID, "text": "echo MARK_1\r"},
	})
	var sendOut map[string]any
	_ = json.Unmarshal([]byte(sendResp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)), &sendOut)
	cursor := int64(sendOut["cursor"].(float64))

	// Output arrives BEFORE wait_for_output is called.
	_, _ = io.WriteString(peer, "result-a\r\nMARK_1\r\n")
	time.Sleep(25 * time.Millisecond)

	// 2. read_output with waitPattern and sinceCursor matches immediately.
	waitResp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "read_output",
		"arguments": map[string]any{"sessionId": info.ID, "waitPattern": "MARK_1", "sinceCursor": cursor, "timeoutMs": 1000},
	})
	if waitResp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("expected read_output(waitPattern, sinceCursor) to succeed: %+v", waitResp.Result)
	}

	// 3. read_output with sinceCursor returns only new lines (no history-line).
	readResp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "read_output",
		"arguments": map[string]any{"sessionId": info.ID, "sinceCursor": cursor},
	})
	readText := readResp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(readText, "history-line") || !strings.Contains(readText, "result-a") {
		t.Fatalf("expected incremental output without history, got %s", readText)
	}

	// 4. Single-call send_input with waitPattern.
	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = io.WriteString(peer, "single-call-ok\r\n")
	}()
	comboResp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name": "send_input",
		"arguments": map[string]any{
			"sessionId":   info.ID,
			"text":        "echo single\r",
			"waitPattern": "single-call-ok",
			"timeoutMs":   2000,
		},
	})
	if comboResp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("expected send_input(waitPattern) to succeed: %+v", comboResp.Result)
	}
	comboText := comboResp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(comboText, "single-call-ok") {
		t.Fatalf("expected matched output in send_input response, got %s", comboText)
	}
}

func TestListSessionsEnhanced(t *testing.T) {
	_, terms, url, token := startTestMCP(t)
	be, peer := newPipePair()
	defer peer.Close()
	info := terms.Attach("ssh", "pi", "pi@pi:22", be)
	_ = terms.Resize(info.ID, 100, 30)

	_, _ = io.WriteString(peer, "pi@dennispi:~$ cd project/elec_fish_bowl/")
	time.Sleep(25 * time.Millisecond)

	resp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "discover",
		"arguments": map[string]any{"scope": "sessions"},
	})
	if resp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("discover(sessions) failed: %+v", resp.Result)
	}
	text := resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var out struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(out.Sessions))
	}
	s := out.Sessions[0]
	if s["state"] != "connected" || s["cols"].(float64) != 100 || s["rows"].(float64) != 30 {
		t.Fatalf("unexpected session state/dims: %+v", s)
	}
	if !strings.Contains(s["currentLine"].(string), "cd project/elec_fish_bowl/") {
		t.Fatalf("expected currentLine to show half-typed command, got %q", s["currentLine"])
	}
}

func TestLocalExecAndApproval(t *testing.T) {
	mod, _, url, token := startTestMCP(t)

	// 1. Success (exitCode 0)
	okCmd := "echo hello-local"
	if runtime.GOOS == "windows" {
		okCmd = "Write-Output hello-local"
	}
	resp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "local", "command": okCmd},
	})
	if resp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("exec(local) failed: %+v", resp.Result)
	}
	var out map[string]any
	_ = json.Unmarshal([]byte(resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)), &out)
	if out["exitCode"].(float64) != 0 || !strings.Contains(out["stdout"].(string), "hello-local") {
		t.Fatalf("unexpected exec(local) output: %+v", out)
	}

	// 1b. UTF-8 output (Traditional Chinese) intact without mojibake
	utf8Cmd := "echo 測試UTF8"
	if runtime.GOOS == "windows" {
		utf8Cmd = "Write-Output '測試UTF8'"
	}
	resp = rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "local", "command": utf8Cmd},
	})
	if resp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("exec(local) utf8 failed: %+v", resp.Result)
	}
	_ = json.Unmarshal([]byte(resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)), &out)
	if out["exitCode"].(float64) != 0 || !strings.Contains(out["stdout"].(string), "測試UTF8") {
		t.Fatalf("expected UTF-8 output without mojibake, got: %+v", out)
	}

	// 2. Non-zero exitCode
	failCmd := "exit 7"
	resp = rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "local", "command": failCmd},
	})
	_ = json.Unmarshal([]byte(resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)), &out)
	if out["exitCode"].(float64) != 7 {
		t.Fatalf("expected exitCode 7, got %+v", out)
	}

	// 3. Timeout
	sleepCmd := "sleep 5"
	if runtime.GOOS == "windows" {
		sleepCmd = "Start-Sleep -Seconds 5"
	}
	resp = rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "local", "command": sleepCmd, "timeoutMs": 150},
	})
	_ = json.Unmarshal([]byte(resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)), &out)
	if out["timedOut"] != true || out["exitCode"].(float64) != -1 {
		t.Fatalf("expected timeout, got %+v", out)
	}

	// 4. Sensitive command requires approval in semi-auto mode
	resCh := make(chan rpcResponse, 1)
	go func() {
		resCh <- rpcCall(t, url, token, "tools/call", map[string]any{
			"name":      "exec",
			"arguments": map[string]any{"target": "local", "command": "rm -rf /tmp/nonexistent-test"},
		})
	}()
	var pendingID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		act := mod.Activity()
		if len(act.Pending) == 1 {
			pendingID = act.Pending[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatalf("expected exec(local) sensitive command to pause for approval")
	}
	_ = mod.ResolveApproval(pendingID, DecisionDeny, "test deny")
	denyResp := <-resCh
	if denyResp.Result.(map[string]any)["isError"] != true {
		t.Fatalf("expected denied error, got %+v", denyResp.Result)
	}
}

func TestSSHExecWithTestSSHD(t *testing.T) {
	srv, err := testsshd.Start(testsshd.Config{
		User:     "dev",
		Password: "dev",
		Exec: func(cmd string, _ io.Reader, stdout, stderr io.Writer) int {
			if cmd == "fail" {
				_, _ = io.WriteString(stderr, "boom\n")
				return 42
			}
			_, _ = io.WriteString(stdout, "ran:"+cmd+"\n")
			return 0
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	dir := t.TempDir()
	store, err := config.OpenPath(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	terms := terminal.NewManager(noopEmit{})
	sshMod := sshterm.New(terms, store, nil)
	if err := sshMod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer sshMod.Stop()

	res, err := sshMod.Connect(sshterm.Options{
		Host:          "127.0.0.1",
		Port:          srv.Port(),
		User:          "dev",
		Auth:          "password",
		Password:      "dev",
		AcceptHostKey: ssh.FingerprintSHA256(srv.HostKey),
		Cols:          80,
		Rows:          24,
	})
	if err != nil || res.Session == nil {
		t.Fatalf("ssh connect failed: res=%+v err=%v", res, err)
	}
	defer terms.Close(res.Session.ID)

	mod := New(Deps{
		ConfigDir: dir,
		Terms:     terms,
		SSH:       sshMod,
		Emit:      noopEmit{},
	})
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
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

	// 1. Success exec
	resp := rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": res.Session.ID, "command": "uname -a"},
	})
	var out map[string]any
	_ = json.Unmarshal([]byte(resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)), &out)
	if out["exitCode"].(float64) != 0 || out["stdout"].(string) != "ran:uname -a\n" {
		t.Fatalf("unexpected exec(ssh) ok result: %+v", out)
	}

	// 2. Non-zero exitCode + stderr
	resp = rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": res.Session.ID, "command": "fail"},
	})
	_ = json.Unmarshal([]byte(resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)), &out)
	if out["exitCode"].(float64) != 42 || out["stderr"].(string) != "boom\n" {
		t.Fatalf("unexpected exec(ssh) fail result: %+v", out)
	}

	// 3. Check activity log records exit code detail
	act := mod.Activity()
	if len(act.Entries) == 0 || act.Entries[0].Detail != "exit=42" {
		t.Fatalf("expected activity detail exit=42, got %+v", act.Entries)
	}
}

func TestADBExecUnavailableAndSensitive(t *testing.T) {
	if sens, _ := classifySensitive("exec", map[string]any{"target": "adb:emu-5554"}, "sudo reboot", nil); !sens {
		t.Fatal("expected exec(adb) 'sudo reboot' to be classified sensitive")
	}
	if !isMutatingTool("exec", map[string]any{"target": "local"}) {
		t.Fatal("expected exec to be mutating")
	}
	_, _, url, token := startTestMCP(t)
	resp := rpcCall(t, url, token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "adb:emu-5554", "command": "getprop ro.build.version.release"},
	})
	if resp.Result.(map[string]any)["isError"] != true {
		t.Fatalf("expected error when ADB module is unavailable, got %+v", resp.Result)
	}
}

func waitForTailLines(t *testing.T, terms *terminal.Manager, sid string, substr string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var joined string
	for time.Now().Before(deadline) {
		lines, err := terms.TailLines(sid, 100)
		if err == nil {
			joined = strings.Join(lines, "\n")
			if strings.Contains(joined, substr) {
				return joined
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q in TailLines(%s); got:\n%s", substr, sid, joined)
	return ""
}

func TestExecDisplayStreamAndRecreate(t *testing.T) {
	srv, err := testsshd.Start(testsshd.Config{
		User:     "dev",
		Password: "dev",
		Exec: func(cmd string, _ io.Reader, stdout, stderr io.Writer) int {
			_, _ = io.WriteString(stdout, "ssh-out-ok\n")
			_, _ = io.WriteString(stderr, "ssh-err-warn\n")
			return 0
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	dir := t.TempDir()
	store, err := config.OpenPath(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	terms := terminal.NewManager(noopEmit{})
	sshMod := sshterm.New(terms, store, nil)
	if err := sshMod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer sshMod.Stop()

	res, err := sshMod.Connect(sshterm.Options{
		Host:          "127.0.0.1",
		Port:          srv.Port(),
		User:          "dev",
		Auth:          "password",
		Password:      "dev",
		AcceptHostKey: ssh.FingerprintSHA256(srv.HostKey),
		Cols:          80,
		Rows:          24,
	})
	if err != nil || res.Session == nil {
		t.Fatalf("ssh connect failed: res=%+v err=%v", res, err)
	}
	defer terms.Close(res.Session.ID)

	mod := New(Deps{
		ConfigDir: dir,
		Terms:     terms,
		SSH:       sshMod,
		Emit:      noopEmit{},
	})
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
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

	// 1. Run exec(local) with both stdout and stderr.
	localCmd := "echo local-out-1; echo local-err-1 >&2"
	if runtime.GOOS == "windows" {
		localCmd = "[Console]::Out.WriteLine('local-out-1'); [Console]::Error.WriteLine('local-err-1')"
	}
	resp := rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "local", "command": localCmd},
	})
	if resp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("exec(local) failed: %+v", resp.Result)
	}

	// Find the created local exec display session and verify ActivityEntry.SessionID.
	var localDispID string
	for _, s := range terms.List() {
		if s.Kind == "exec" && s.Machine == "local" {
			localDispID = s.ID
			break
		}
	}
	if localDispID == "" {
		t.Fatalf("expected a kind=='exec' display session for exec(local); sessions=%+v", terms.List())
	}
	if act := mod.Activity(); len(act.Entries) == 0 || act.Entries[0].SessionID != localDispID {
		t.Fatalf("expected latest ActivityEntry.SessionID == %q, got %+v", localDispID, act.Entries)
	}
	localTail := waitForTailLines(t, terms, localDispID, "✓ exit 0")
	for _, want := range []string{"local-out-1", "local-err-1", "✓ exit 0"} {
		if !strings.Contains(localTail, want) {
			t.Fatalf("local display TailLines missing %q:\n%s", want, localTail)
		}
	}
	if !strings.Contains(localTail, "$ ") {
		t.Fatalf("local display TailLines missing command prompt:\n%s", localTail)
	}

	// 2. Run exec(ssh) and verify its exec display session output.
	resp = rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": res.Session.ID, "command": "check-health"},
	})
	if resp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("exec(ssh) failed: %+v", resp.Result)
	}
	var sshDispID string
	for _, s := range terms.List() {
		if s.Kind == "exec" && s.ID != localDispID {
			sshDispID = s.ID
			break
		}
	}
	if sshDispID == "" {
		t.Fatalf("expected a kind=='exec' display session for exec(ssh); sessions=%+v", terms.List())
	}
	sshTail := waitForTailLines(t, terms, sshDispID, "✓ exit 0")
	for _, want := range []string{"check-health", "ssh-out-ok", "ssh-err-warn", "✓ exit 0"} {
		if !strings.Contains(sshTail, want) {
			t.Fatalf("ssh display TailLines missing %q:\n%s", want, sshTail)
		}
	}

	// 3. discover(sessions) must exclude kind == "exec" read-only display tabs.
	listResp := rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "discover",
		"arguments": map[string]any{"scope": "sessions"},
	})
	listText := listResp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var listOut struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(listText), &listOut); err != nil {
		t.Fatal(err)
	}
	if len(listOut.Sessions) != 1 || listOut.Sessions[0]["id"] != res.Session.ID {
		t.Fatalf("expected discover(sessions) to return only SSH session %q (excluding exec tabs), got %+v", res.Session.ID, listOut.Sessions)
	}

	// 4. Closing the display tab and calling exec(local) again recreates a fresh display session.
	if err := terms.Close(localDispID); err != nil {
		t.Fatalf("closing local display tab failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := terms.Get(localDispID); !ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := terms.Get(localDispID); ok {
		t.Fatalf("expected display session %q to close", localDispID)
	}

	reCmd := "echo recreated-ok"
	if runtime.GOOS == "windows" {
		reCmd = "[Console]::Out.WriteLine('recreated-ok')"
	}
	resp = rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "local", "command": reCmd},
	})
	if resp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("second exec(local) failed: %+v", resp.Result)
	}
	var newLocalDispID string
	for _, s := range terms.List() {
		if s.Kind == "exec" && s.Machine == "local" {
			newLocalDispID = s.ID
			break
		}
	}
	if newLocalDispID == "" || newLocalDispID == localDispID {
		t.Fatalf("expected a fresh exec display session ID != %q, got %q", localDispID, newLocalDispID)
	}
	reTail := waitForTailLines(t, terms, newLocalDispID, "✓ exit 0")
	if !strings.Contains(reTail, "recreated-ok") {
		t.Fatalf("recreated display TailLines missing 'recreated-ok':\n%s", reTail)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestStdioBridgeExitsWhenServerStops(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	mod := New(Deps{
		ConfigDir: dir,
		Terms:     terminal.NewManager(noopEmit{}),
		Devices:   device.NewRegistry(noopEmit{}),
		Emit:      noopEmit{},
	})
	mod.mu.Lock()
	mod.settings.Port = port
	s := mod.settings
	mod.mu.Unlock()
	if err := saveSettings(filepath.Join(dir, "mcp.json"), s); err != nil {
		t.Fatal(err)
	}
	if err := mod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mod.Stop() })

	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})
	var out syncBuffer

	bridgeErr := make(chan error, 1)
	go func() {
		bridgeErr <- RunStdioBridge(dir, pr, &out)
	}()

	if _, err := io.WriteString(pw, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(out.String(), `"result"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(out.String(), `"result"`) {
		t.Fatalf("timed out waiting for ping result in bridge output; got %q", out.String())
	}

	// Allow the SSE watcher to establish /sse before stopping the server.
	time.Sleep(100 * time.Millisecond)

	if err := mod.Stop(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-bridgeErr:
		if err != nil {
			t.Fatalf("expected RunStdioBridge to exit with nil when server stops, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for RunStdioBridge to exit after server stopped")
	}
}

func TestFSUploadAndDownload(t *testing.T) {
	if sens, _ := classifySensitive("fs_transfer", map[string]any{"direction": "upload", "remotePath": "/etc/hosts"}, "", nil); !sens {
		t.Fatal("expected fs_transfer(upload) to /etc/hosts to be classified sensitive")
	}

	remoteRoot := t.TempDir()
	srv, err := testsshd.Start(testsshd.Config{
		User:     "dev",
		Password: "dev",
		SFTPRoot: remoteRoot,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	dir := t.TempDir()
	store, err := config.OpenPath(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	terms := terminal.NewManager(noopEmit{})
	sshMod := sshterm.New(terms, store, nil)
	if err := sshMod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer sshMod.Stop()

	sftpMod := sftpfs.New(sshMod, noopEmit{})
	if err := sftpMod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer sftpMod.Stop()

	res, err := sshMod.Connect(sshterm.Options{
		Host:          "127.0.0.1",
		Port:          srv.Port(),
		User:          "dev",
		Auth:          "password",
		Password:      "dev",
		AcceptHostKey: ssh.FingerprintSHA256(srv.HostKey),
		Cols:          80,
		Rows:          24,
	})
	if err != nil || res.Session == nil {
		t.Fatalf("ssh connect failed: res=%+v err=%v", res, err)
	}
	defer terms.Close(res.Session.ID)

	mod := New(Deps{
		ConfigDir: dir,
		Terms:     terms,
		SSH:       sshMod,
		SFTP:      sftpMod,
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

	localSrcDir := t.TempDir()
	srcFile := filepath.Join(localSrcDir, "sample.png")
	payload := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d}, []byte("IHDR-binary-payload-hello")...)
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	// Upload local binary file to remote SFTP root (named destination).
	upResp := rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name": "fs_transfer",
		"arguments": map[string]any{
			"fsId":       res.Session.ID,
			"direction":  "upload",
			"localPath":  srcFile,
			"remotePath": "uploaded.png",
		},
	})
	if upResp.Error != nil || upResp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("fs_transfer(upload) failed: %+v", upResp)
	}
	gotRemote, err := os.ReadFile(filepath.Join(remoteRoot, "uploaded.png"))
	if err != nil {
		t.Fatalf("read remote uploaded file: %v", err)
	}
	if !bytes.Equal(gotRemote, payload) {
		t.Fatalf("remote uploaded bytes mismatch: got %x want %x", gotRemote, payload)
	}

	// Download remote file back to a fresh local directory.
	localDstDir := filepath.Join(t.TempDir(), "downloads")
	dlResp := rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name": "fs_transfer",
		"arguments": map[string]any{
			"fsId":       res.Session.ID,
			"direction":  "download",
			"remotePath": "uploaded.png",
			"localPath":  localDstDir,
		},
	})
	if dlResp.Error != nil || dlResp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("fs_transfer(download) failed: %+v", dlResp)
	}
	gotLocal, err := os.ReadFile(filepath.Join(localDstDir, "uploaded.png"))
	if err != nil {
		t.Fatalf("read downloaded local file: %v", err)
	}
	if !bytes.Equal(gotLocal, payload) {
		t.Fatalf("downloaded bytes mismatch: got %x want %x", gotLocal, payload)
	}
}

func TestUTF8LineWriterMixedUTF8AndBig5(t *testing.T) {
	var dst bytes.Buffer
	w := newUTF8LineWriter(&dst)

	utf8Line := "error: 程序無法存取檔案\r\n"
	big5LineText := "成功: 嘗試執行排程工作 \"OutlookMCP\"。\r\n"
	trailingText := "警告: 尚未換行的尾端訊息"

	enc := traditionalchinese.Big5.NewEncoder()
	big5Line, err := enc.Bytes([]byte(big5LineText))
	if err != nil {
		t.Fatalf("encode big5 line: %v", err)
	}
	trailingBig5, err := enc.Bytes([]byte(trailingText))
	if err != nil {
		t.Fatalf("encode trailing big5: %v", err)
	}

	if _, err := w.Write([]byte(utf8Line)); err != nil {
		t.Fatalf("write utf8 line: %v", err)
	}
	if _, err := w.Write(big5Line); err != nil {
		t.Fatalf("write big5 line: %v", err)
	}
	if _, err := w.Write(trailingBig5); err != nil {
		t.Fatalf("write trailing big5: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}

	want := utf8Line + big5LineText + trailingText
	if got := dst.String(); got != want {
		t.Fatalf("decoded output mismatch:\n got: %q\nwant: %q", got, want)
	}
}
