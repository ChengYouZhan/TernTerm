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

	"ternterm/internal/config"
	"ternterm/internal/device"
	"ternterm/internal/sftpfs"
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

func TestCompactDiscoverLSAndJobListFormatting(t *testing.T) {
	// B3: discover omits :22, auth=, and id= for unique profile names, but keeps id= for duplicates.
	disc := formatDiscoverResult(map[string]any{
		"profiles": []config.SSHProfile{
			{ID: "p1", Name: "vmware", User: "rd", Host: "10.0.0.1", Port: 22, Auth: "password"},
			{ID: "p2", Name: "cf", User: "pi", Host: "ssh.example.com", Port: 2222, Auth: "key", Group: "prod"},
			{ID: "p3", Name: "dup", User: "a", Host: "h1", Port: 22},
			{ID: "p4", Name: "DUP", User: "b", Host: "h2", Port: 22},
		},
		"devices": []device.Device{
			{ID: "dev1", Kind: device.KindADB, Name: "dev1", State: "device"},
			{ID: "dev2", Kind: device.KindADB, Name: "dev2", State: "unauthorized"},
		},
	})
	if strings.Contains(disc, "auth=") || strings.Contains(disc, ":22 ") || strings.Contains(disc, "id=p1") || strings.Contains(disc, "id=p2") {
		t.Fatalf("discover still contains verbose fields:\n%s", disc)
	}
	if !strings.Contains(disc, "vmware  rd@10.0.0.1") || !strings.Contains(disc, "cf  pi@ssh.example.com:2222  group=prod") {
		t.Fatalf("discover missing expected compact profiles:\n%s", disc)
	}
	if !strings.Contains(disc, "id=p3") || !strings.Contains(disc, "id=p4") {
		t.Fatalf("discover must include id= for ambiguous profile names:\n%s", disc)
	}
	if strings.Contains(disc, "state=device") || !strings.Contains(disc, "state=unauthorized") {
		t.Fatalf("discover device state filtering mismatch:\n%s", disc)
	}

	// B4: ls compact puts dirs first without sizes, files as "name size", links as "name@"; long adds mode.
	entries := []sftpfs.Entry{
		{Name: "b.txt", Size: 100, Mode: "-rw-r--r--"},
		{Name: "docs", Size: 4096, Mode: "drwxr-xr-x", IsDir: true},
		{Name: "link", Size: 5, Mode: "lrwxrwxrwx", IsLink: true},
	}
	compact := formatFSOpResult("list", false, entries)
	if compact != "docs/\nb.txt 100\nlink@" {
		t.Fatalf("compact ls = %q, want %q", compact, "docs/\nb.txt 100\nlink@")
	}
	longOut := formatFSOpResult("list", true, entries)
	if !strings.Contains(longOut, "drwxr-xr-x") || !strings.Contains(longOut, "-rw-r--r--") {
		t.Fatalf("long ls missing permissions: %q", longOut)
	}

	// B5: job list compact omits out/err bytes and formats seconds.
	jl := formatExecJobResult("list", map[string]any{
		"jobs": []map[string]any{
			{"jobId": "job10", "status": "running", "durationMs": int64(12300), "target": "vmware", "command": "./build.sh", "stdoutTotalBytes": int64(500), "stderrTotalBytes": int64(0)},
		},
	})
	if strings.Contains(jl, "out=") || !strings.Contains(jl, "job10 running 12.3s vmware  ./build.sh") {
		t.Fatalf("compact job list = %q", jl)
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
