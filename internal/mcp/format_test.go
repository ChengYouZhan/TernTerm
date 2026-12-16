package mcp

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPlainTextOutputPreservesNewlinesAndAngleBrackets(t *testing.T) {
	_, _, url, token := startTestMCP(t)

	cmd := `printf 'line1 <tag> & "q"\nline2 > end\n'`
	if runtime.GOOS == "windows" {
		cmd = `Write-Output 'line1 <tag> & "q"'; Write-Output 'line2 > end'`
	}

	params, _ := json.Marshal(map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "local", "command": cmd},
	})
	body, _ := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  "tools/call",
		Params:  params,
	})
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rawWire, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	// Raw JSON-RPC wire response must not HTML-escape <, >, or &.
	if strings.Contains(string(rawWire), `\u003c`) || strings.Contains(string(rawWire), `\u003e`) || strings.Contains(string(rawWire), `\u0026`) {
		t.Fatalf("wire response still HTML-escaped <, >, or &: %s", rawWire)
	}

	var rpc rpcResponse
	if err := json.Unmarshal(rawWire, &rpc); err != nil {
		t.Fatal(err)
	}
	text := rpc.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)

	// Tool text must be plain text, not a JSON object.
	if strings.HasPrefix(strings.TrimSpace(text), "{") {
		t.Fatalf("expected plain text output, got JSON: %s", text)
	}
	if !strings.Contains(text, "line1 <tag> & \"q\"\nline2 > end") &&
		!strings.Contains(text, "line1 <tag> & \"q\"\r\nline2 > end") {
		t.Fatalf("expected real newlines and raw <, >, & in output, got:\n%s", text)
	}
}

func TestOneLineUTF8Truncation(t *testing.T) {
	s := "Copyright (C) Microsoft Corporation. 著作權所有，並保留所有權利。"
	got := oneLine(s, 45)
	if !utf8.ValidString(got) {
		t.Fatalf("oneLine produced invalid UTF-8: %q", got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected ellipsis suffix, got %q", got)
	}
	if len([]rune(got)) != 45 {
		t.Fatalf("expected 45 runes, got %d (%q)", len([]rune(got)), got)
	}
}
