package mcp

import (
	"io"
	"strings"
	"testing"
	"time"
)

// The AI Exec tab must show the tool by the name agents and docs use.
func TestExecDisplayUsesToolName(t *testing.T) {
	mod, _, url, token := startTestMCP(t)
	rpcCall(t, url, token, "tools/call", map[string]any{"name": "exec", "arguments": map[string]any{"target": "local", "command": "echo hi"}})
	mod.mu.Lock()
	var id string
	for _, d := range mod.execDisplays {
		id = d.sessionID
	}
	mod.mu.Unlock()
	if id == "" {
		t.Fatal("no AI Exec tab")
	}
	time.Sleep(50 * time.Millisecond)
	lines, err := mod.deps.Terms.TailLines(id, 50)
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	all := strings.Join(lines, "\n")
	if !strings.Contains(all, "] exec · ") || strings.Contains(all, "_exec") {
		t.Fatalf("header does not name the exec tool:\n%s", all)
	}
}
