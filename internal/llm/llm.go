// Package llm talks to a local language model server through the
// OpenAI-compatible HTTP API (/v1/models, /v1/chat/completions), which
// Ollama, LM Studio, llama.cpp's server and vLLM all provide.
//
// Plugins never reach the network themselves (their iframe has no network
// access); they ask the host, which calls Chat here. Replies stream back to
// the UI as "llm:chunk" events and end with one "llm:done" event.
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"freextern/internal/config"
	"freextern/internal/events"
	"freextern/internal/secrets"
)

const (
	EventChunk = "llm:chunk" // Chunk
	EventDone  = "llm:done"  // Done

	DefaultBaseURL = "http://localhost:11434/v1" // Ollama
	secretKey      = "llm:apikey"
)

type Message struct {
	Role    string `json:"role"` // system | user | assistant
	Content string `json:"content"`
}

type ChatRequest struct {
	Messages    []Message `json:"messages"`
	Temperature *float64  `json:"temperature,omitempty"`
	MaxTokens   int       `json:"maxTokens,omitempty"`
	// JSON asks the server for a JSON object reply (ignored by servers that
	// don't support it; prompts should ask for JSON as well).
	JSON bool `json:"json,omitempty"`
	// Think overrides the default reasoning effort ("auto"|"off"|"low"|"medium"|"high").
	Think string `json:"think,omitempty"`
}

type Chunk struct {
	ID    string `json:"id"`
	Delta string `json:"delta"`
}

type Done struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Error string `json:"error,omitempty"`
}

// Settings is what the UI shows and edits. The API key itself never leaves
// the backend; HasKey says whether one is stored.
type Settings struct {
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	Think   string `json:"think,omitempty"`
	HasKey  bool   `json:"hasKey"`
}

type Client struct {
	store   *config.Store
	secrets secrets.Store
	emit    events.Emitter
	http    *http.Client

	mu   sync.Mutex
	reqs map[string]context.CancelFunc
}

func New(store *config.Store, sec secrets.Store, emit events.Emitter) *Client {
	return &Client{store: store, secrets: sec, emit: emit, http: &http.Client{}, reqs: map[string]context.CancelFunc{}}
}

func normalizeThink(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off", "none", "low", "medium", "high":
		if strings.ToLower(strings.TrimSpace(raw)) == "none" {
			return "off"
		}
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func (c *Client) Settings() Settings {
	cfg := c.store.LLM()
	s := Settings{BaseURL: cfg.BaseURL, Model: cfg.Model, Think: normalizeThink(cfg.Think)}
	if s.BaseURL == "" {
		s.BaseURL = DefaultBaseURL
	}
	if k, err := c.secrets.Get(secretKey); err == nil && k != "" {
		s.HasKey = true
	}
	return s
}

// SetSettings saves the server and model. apiKey replaces the stored key
// when non-empty; clearKey removes it.
func (c *Client) SetSettings(s Settings, apiKey string, clearKey bool) error {
	base, err := normalizeBase(s.BaseURL)
	if err != nil {
		return err
	}
	switch {
	case clearKey:
		if err := c.secrets.Delete(secretKey); err != nil && !errors.Is(err, secrets.ErrNotFound) {
			return err
		}
	case apiKey != "":
		if err := c.secrets.Set(secretKey, apiKey); err != nil {
			return err
		}
	}
	return c.store.SetLLM(config.LLMConfig{
		BaseURL: base,
		Model:   strings.TrimSpace(s.Model),
		Think:   normalizeThink(s.Think),
	})
}

// normalizeBase accepts "localhost:11434", "http://host:1234" or a full
// ".../v1" URL and returns the API root ending in /v1 (or the given path).
func normalizeBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultBaseURL, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("invalid server URL %q", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path == "" {
		u.Path = "/v1"
	}
	u.RawQuery, u.Fragment = "", ""
	return u.String(), nil
}

func (c *Client) newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	s := c.Settings()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.BaseURL+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if k, err := c.secrets.Get(secretKey); err == nil && k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	return req, nil
}

func httpError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := strings.TrimSpace(string(b))
	if json.Unmarshal(b, &e) == nil && e.Error.Message != "" {
		msg = e.Error.Message
	}
	return fmt.Errorf("LLM server: %s: %s", resp.Status, msg)
}

// Models lists the models the server offers.
func (c *Client) Models(ctx context.Context) ([]string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the LLM server at %s (is it running?): %w", c.Settings().BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(resp)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// Chat starts a streamed completion and returns at once; the reply arrives as
// events tagged with id. A second Chat with the same id cancels the first.
func (c *Client) Chat(parent context.Context, id string, r ChatRequest) error {
	if id == "" {
		return errors.New("missing request id")
	}
	if c.Settings().Model == "" {
		return errors.New("no LLM model selected: open LLM settings and pick one")
	}
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	if old := c.reqs[id]; old != nil {
		old()
	}
	c.reqs[id] = cancel
	c.mu.Unlock()
	go func() {
		text, err := c.stream(ctx, id, r)
		c.mu.Lock()
		delete(c.reqs, id)
		c.mu.Unlock()
		cancel()
		d := Done{ID: id, Text: text}
		if err != nil {
			d.Error = err.Error()
			if errors.Is(err, context.Canceled) {
				d.Error = "canceled"
			}
		}
		c.emit.Emit(EventDone, d)
	}()
	return nil
}

func (c *Client) Cancel(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cancel := c.reqs[id]; cancel != nil {
		cancel()
	}
}

// CancelAll stops every running request (plugins module switched off).
func (c *Client) CancelAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, cancel := range c.reqs {
		cancel()
	}
}

func (c *Client) stream(ctx context.Context, id string, r ChatRequest) (string, error) {
	settings := c.Settings()
	body := map[string]any{
		"model":    settings.Model,
		"messages": r.Messages,
		"stream":   true,
	}
	if r.Temperature != nil {
		body["temperature"] = *r.Temperature
	}
	if r.MaxTokens > 0 {
		body["max_tokens"] = r.MaxTokens
	}
	if r.JSON {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	think := normalizeThink(r.Think)
	if r.Think == "" {
		think = settings.Think
	}
	switch think {
	case "off":
		body["reasoning_effort"] = "none"
		body["think"] = false
	case "low", "medium", "high":
		body["reasoning_effort"] = think
	}

	resp, err := c.post(ctx, body)
	if err != nil && ctx.Err() == nil && (body["response_format"] != nil || body["reasoning_effort"] != nil || body["think"] != nil) {
		msg := strings.ToLower(err.Error())
		retried := false
		if body["response_format"] != nil && strings.Contains(msg, "response_format") {
			delete(body, "response_format")
			retried = true
		}
		if (body["reasoning_effort"] != nil || body["think"] != nil) &&
			(strings.Contains(msg, "reasoning") || strings.Contains(msg, "think") || strings.Contains(msg, "unknown") || strings.Contains(msg, "unrecognized") || strings.Contains(msg, "invalid")) {
			delete(body, "reasoning_effort")
			delete(body, "think")
			retried = true
		}
		if retried {
			resp, err = c.post(ctx, body)
		}
	}
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	// Closing resp.Body as soon as ctx is canceled guarantees sc.Scan()
	// unblocks immediately even when a local LLM server stalls mid-stream.
	doneWatch := make(chan struct{})
	defer close(doneWatch)
	go func() {
		select {
		case <-ctx.Done():
			resp.Body.Close()
		case <-doneWatch:
		}
	}()

	// Batch chunks (~50ms) so fast reasoning models (100+ tok/s) do not flood
	// Wails WebView2's ExecuteScript IPC queue and freeze the window.
	var text strings.Builder
	var pending strings.Builder
	lastFlush := time.Now()
	flush := func(force bool) {
		if pending.Len() == 0 {
			return
		}
		if !force && time.Since(lastFlush) < 50*time.Millisecond && pending.Len() < 512 {
			return
		}
		if ctx.Err() == nil {
			c.emit.Emit(EventChunk, Chunk{ID: id, Delta: pending.String()})
		}
		pending.Reset()
		lastFlush = time.Now()
	}
	emitDelta := func(d string) {
		if d == "" {
			return
		}
		text.WriteString(d)
		pending.WriteString(d)
		flush(false)
	}
	inReasoning := false
	finishReason := ""
	var graceTimer *time.Timer
	stopGrace := func() {
		if graceTimer != nil {
			graceTimer.Stop()
		}
	}
	defer stopGrace()

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		if ctx.Err() != nil {
			break
		}
		line := strings.TrimSpace(sc.Text())
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					Reasoning        string `json:"reasoning"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		if ev.Error != nil {
			flush(true)
			return text.String(), fmt.Errorf("LLM server: %s", ev.Error.Message)
		}
		if len(ev.Choices) > 0 {
			ch := ev.Choices[0]
			delta := ch.Delta
			// Servers like vLLM, llama.cpp, LM Studio and Ollama send reasoning
			// tokens in reasoning_content / reasoning rather than inline <think>
			// tags. Normalize them to <think>...</think> so plugins handle both.
			reasoning := delta.ReasoningContent
			if reasoning == "" {
				reasoning = delta.Reasoning
			}
			if reasoning != "" {
				if !inReasoning {
					emitDelta("<think>")
					inReasoning = true
				}
				emitDelta(reasoning)
			}
			if delta.Content != "" {
				if inReasoning {
					emitDelta("</think>")
					inReasoning = false
				}
				emitDelta(delta.Content)
			}
			if ch.FinishReason != "" {
				finishReason = ch.FinishReason
				// Some local servers emit finish_reason without closing the
				// HTTP stream or sending data: [DONE]. Close after a short
				// grace period so the UI never hangs after thinking finishes.
				if graceTimer == nil {
					graceTimer = time.AfterFunc(2*time.Second, func() { resp.Body.Close() })
				}
			}
		}
	}
	truncatedInThink := inReasoning && finishReason == "length"
	if inReasoning && ctx.Err() == nil {
		emitDelta("</think>")
	}
	flush(true)
	if ctx.Err() != nil {
		return text.String(), ctx.Err()
	}
	// finish_reason "length" means the server stopped generating: the reply
	// is cut off mid-sentence. Report it for every reply, not only for
	// reasoning sent in reasoning_content: many local models stream their
	// thinking as plain content, and a silent cut looks like a hang.
	if truncatedInThink {
		return text.String(), errors.New("the model hit its token limit while thinking — set Thinking to Low or Off, or raise the server's context length")
	}
	if finishReason == "length" {
		return text.String(), errors.New("the reply was cut off: the model hit its token limit (or the server's context length) — send fewer terminal lines, set Thinking to Low or Off, or raise the server's context length")
	}
	// If graceTimer closed resp.Body after finish_reason, treat it as normal EOF.
	if err := sc.Err(); err != nil && finishReason == "" {
		return text.String(), err
	}
	return text.String(), nil
}

func (c *Client) post(ctx context.Context, body map[string]any) (*http.Response, error) {
	req, err := c.newRequest(ctx, http.MethodPost, "/chat/completions", body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("cannot reach the LLM server at %s (is it running?): %w", c.Settings().BaseURL, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, httpError(resp)
	}
	return resp, nil
}
