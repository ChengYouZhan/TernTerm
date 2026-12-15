package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSendInputEnter(t *testing.T) {
	mod, terms, url, token := startTestMCP(t)
	// Hex input is sensitive and would wait for an approval nobody gives here.
	if err := mod.SetMode(ModeFullAuto); err != nil {
		t.Fatal(err)
	}
	be, peer := newPipePair()
	defer peer.Close()
	info := terms.Attach("ssh", "pi", "pi@pi:22", be)
	typed := make(chan string, 16)
	go func() {
		buf := make([]byte, 1024)
		for {
			n, err := peer.Read(buf)
			if err != nil {
				return
			}
			typed <- string(buf[:n])
		}
	}()
	call := func(args map[string]any) (map[string]any, string, bool) {
		args["sessionId"] = info.ID
		res := rpcCall(t, url, token, "tools/call", map[string]any{"name": "send_input", "arguments": args}).Result.(map[string]any)
		text := res["content"].([]any)[0].(map[string]any)["text"].(string)
		var out map[string]any
		_ = json.Unmarshal([]byte(text), &out)
		return out, text, res["isError"] == true
	}
	sent := func() string {
		s := ""
		for {
			select {
			case p := <-typed:
				s += p
			case <-time.After(150 * time.Millisecond):
				return s
			}
		}
	}

	for _, c := range []struct {
		args map[string]any
		want string
		note bool
	}{
		{map[string]any{"text": "ls", "enter": true}, "ls\r", false},
		{map[string]any{"text": "ls\n", "enter": true}, "ls\r", false}, // not pressed twice
		{map[string]any{"enter": true}, "\r", false},
		{map[string]any{"text": "ls\r"}, "ls\r", false},
		{map[string]any{"text": "ls"}, "ls", true},
		{map[string]any{"text": `cat app.log\n`}, `cat app.log\n`, true}, // typed as is, but pointed out
		{map[string]any{"text": "\x03"}, "\x03", false},                  // Ctrl+C needs no Enter
	} {
		out, text, isErr := call(c.args)
		if isErr {
			t.Errorf("%v: %s", c.args, text)
			continue
		}
		if got := sent(); got != c.want {
			t.Errorf("%v typed %q, want %q", c.args, got, c.want)
		}
		if _, has := out["note"]; has != c.note {
			t.Errorf("%v note = %v, want present=%v", c.args, out["note"], c.note)
		}
	}

	// A wait that times out because nothing was submitted says why.
	if _, text, isErr := call(map[string]any{"text": "ls", "waitPattern": "never", "timeoutMs": 100}); !isErr || !strings.Contains(text, "Enter was not pressed") {
		t.Errorf("timeout message = %q", text)
	}
	if _, _, isErr := call(map[string]any{"hex": "AA", "enter": true}); !isErr {
		t.Error("hex with enter must be rejected")
	}
}
