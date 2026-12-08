package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"freextern/internal/config"
	"freextern/internal/secrets"
)

type rec struct {
	mu     sync.Mutex
	chunks []string
	done   chan Done
}

func (r *rec) Emit(name string, data ...any) {
	switch v := data[0].(type) {
	case Chunk:
		r.mu.Lock()
		r.chunks = append(r.chunks, v.Delta)
		r.mu.Unlock()
	case Done:
		r.done <- v
	}
}

func newClient(t *testing.T, h http.HandlerFunc) (*Client, *rec, secrets.Store) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	store, err := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	sec := &secrets.Memory{}
	r := &rec{done: make(chan Done, 1)}
	c := New(store, sec, r)
	if err := c.SetSettings(Settings{BaseURL: srv.URL, Model: "m1"}, "", false); err != nil {
		t.Fatal(err)
	}
	return c, r, sec
}

func waitDone(t *testing.T, r *rec) Done {
	t.Helper()
	select {
	case d := <-r.done:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("no llm:done")
		return Done{}
	}
}

func TestChatStreams(t *testing.T) {
	var got map[string]any
	var auth string
	c, r, _ := newClient(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, req)
			return
		}
		auth = req.Header.Get("Authorization")
		json.NewDecoder(req.Body).Decode(&got)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, part := range []string{"Hel", "lo", " world"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", part)
			w.(http.Flusher).Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	if err := c.SetSettings(Settings{BaseURL: c.Settings().BaseURL, Model: "m1"}, "sk-test", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Chat(context.Background(), "r1", ChatRequest{Messages: []Message{{"user", "hi"}}, JSON: true}); err != nil {
		t.Fatal(err)
	}
	d := waitDone(t, r)
	if d.Error != "" || d.Text != "Hello world" || d.ID != "r1" {
		t.Fatalf("done = %+v", d)
	}
	if strings.Join(r.chunks, "") != "Hello world" {
		t.Fatalf("chunks = %v", r.chunks)
	}
	if got["model"] != "m1" || got["stream"] != true || got["response_format"] == nil {
		t.Fatalf("request body = %v", got)
	}
	if auth != "Bearer sk-test" {
		t.Fatalf("auth = %q", auth)
	}
}

func TestChatServerErrorAndCancel(t *testing.T) {
	block := make(chan struct{})
	c, r, _ := newClient(t, func(w http.ResponseWriter, req *http.Request) {
		var body map[string]any
		json.NewDecoder(req.Body).Decode(&body)
		if body["messages"].([]any)[0].(map[string]any)["content"] == "fail" {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"message":"model \"m1\" not found"}}`)
			return
		}
		w.(http.Flusher).Flush()
		select {
		case <-block:
		case <-req.Context().Done():
		}
	})
	defer close(block)

	c.Chat(context.Background(), "a", ChatRequest{Messages: []Message{{"user", "fail"}}})
	if d := waitDone(t, r); !strings.Contains(d.Error, `model "m1" not found`) {
		t.Fatalf("error = %q", d.Error)
	}

	c.Chat(context.Background(), "b", ChatRequest{Messages: []Message{{"user", "slow"}}})
	time.Sleep(100 * time.Millisecond)
	c.Cancel("b")
	if d := waitDone(t, r); d.Error != "canceled" {
		t.Fatalf("cancel = %+v", d)
	}
}

func TestModelsAndBaseURL(t *testing.T) {
	c, _, _ := newClient(t, func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"qwen2.5:7b"},{"id":"llama3.2"}]}`)
	})
	ms, err := c.Models(context.Background())
	if err != nil || strings.Join(ms, ",") != "qwen2.5:7b,llama3.2" {
		t.Fatalf("models = %v, %v", ms, err)
	}
	for in, want := range map[string]string{
		"localhost:11434":        "http://localhost:11434/v1",
		"http://127.0.0.1:1234/": "http://127.0.0.1:1234/v1",
		"https://box/api/v1":     "https://box/api/v1",
		"":                       DefaultBaseURL,
	} {
		if got, err := normalizeBase(in); err != nil || got != want {
			t.Errorf("normalizeBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := normalizeBase("ftp://x"); err == nil {
		t.Error("ftp URL accepted")
	}
}

func TestChatStreamsReasoning(t *testing.T) {
	c, r, _ := newClient(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"step 1\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning\":\" and 2\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Final answer\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	if err := c.Chat(context.Background(), "r2", ChatRequest{Messages: []Message{{"user", "think"}}}); err != nil {
		t.Fatal(err)
	}
	d := waitDone(t, r)
	if d.Error != "" || d.Text != "<think>step 1 and 2</think>Final answer" {
		t.Fatalf("done = %+v", d)
	}
}

func TestChatThinkOption(t *testing.T) {
	var got map[string]any
	c, r, _ := newClient(t, func(w http.ResponseWriter, req *http.Request) {
		json.NewDecoder(req.Body).Decode(&got)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	if err := c.Chat(context.Background(), "t1", ChatRequest{Messages: []Message{{"user", "hi"}}, Think: "off"}); err != nil {
		t.Fatal(err)
	}
	if d := waitDone(t, r); d.Error != "" || d.Text != "ok" {
		t.Fatalf("done = %+v", d)
	}
	if got["reasoning_effort"] != "none" || got["think"] != false {
		t.Fatalf("request body = %v", got)
	}
}

// Models that stream their thinking as plain content (no reasoning_content)
// used to end silently when the token limit was hit, which looked like a hang.
func TestChatTruncatedInContent(t *testing.T) {
	c, r, _ := newClient(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Thinking Process:\\n1. check df -\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"length\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	if err := c.Chat(context.Background(), "t3", ChatRequest{Messages: []Message{{"user", "hi"}}}); err != nil {
		t.Fatal(err)
	}
	d := waitDone(t, r)
	if !strings.Contains(d.Error, "token limit") || !strings.Contains(d.Text, "check df -") {
		t.Fatalf("expected token limit error with the partial text, got %+v", d)
	}
}

func TestChatTruncatedInThinking(t *testing.T) {
	c, r, _ := newClient(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"still thinking...\"},\"finish_reason\":\"length\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	if err := c.Chat(context.Background(), "t2", ChatRequest{Messages: []Message{{"user", "hi"}}}); err != nil {
		t.Fatal(err)
	}
	d := waitDone(t, r)
	if !strings.Contains(d.Error, "token limit") {
		t.Fatalf("expected token limit error, got %+v", d)
	}
}
