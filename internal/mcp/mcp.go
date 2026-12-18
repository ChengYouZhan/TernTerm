// Package mcp exposes Ternterm as a standard Model Context Protocol (MCP)
// server so external AI Agents can discover devices, open/close sessions,
// run terminal commands, manage files/tunnels/scripts, and sample system
// metrics — while streaming every connected device and command live to the
// Ternterm UI with configurable security control (semi-auto / manual / full-auto).
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"

	"ternterm/internal/adb"
	"ternterm/internal/config"
	"ternterm/internal/device"
	"ternterm/internal/events"
	"ternterm/internal/localshell"
	"ternterm/internal/scripts"
	"ternterm/internal/serialconsole"
	"ternterm/internal/sftpfs"
	"ternterm/internal/sshfwd"
	"ternterm/internal/sshterm"
	"ternterm/internal/sysmon"
	"ternterm/internal/terminal"
	"ternterm/internal/textfile"
	"ternterm/internal/version"
)

const protocolVersion = "2024-11-05"

// OpenedEvent is emitted on "term:opened" when an Agent opens a terminal
// session from the backend so the UI immediately creates a visible tab
// (or attaches an AI Exec display to its parent terminal tab).
type OpenedEvent struct {
	Info            terminal.Info `json:"info"`
	FSID            string        `json:"fsId,omitempty"`
	DeviceID        string        `json:"deviceId,omitempty"`
	ParentSessionID string        `json:"parentSessionId,omitempty"`
	Origin          string        `json:"origin"` // "agent"
	AgentName       string        `json:"agentName"`
}

// Deps bundles the Ternterm subsystems that MCP tools operate on.
type Deps struct {
	ConfigDir       string
	Store           *config.Store
	Terms           *terminal.Manager
	Devices         *device.Registry
	Local           *localshell.Module
	SSH             *sshterm.Module
	SSHFwd          *sshfwd.Module
	SysMon          *sysmon.Module
	SFTP            *sftpfs.Module
	Serial          *serialconsole.Module
	ADB             *adb.Module
	Scripts         *scripts.Module
	Emit            events.Emitter
	IsModuleEnabled func(id string) bool
}

type pendingApproval struct {
	req ApprovalRequest
	ch  chan ApprovalDecision
}

// Module is the toggleable MCP Server micro-kernel module (off by default).
type Module struct {
	deps         Deps
	settingsPath string
	activity     *activityStore

	mu         sync.Mutex
	settings   Settings
	running    bool
	paused     bool
	listenAddr string
	ln         net.Listener
	srv        *http.Server
	unsubTap   func()
	agentName  string
	pending      map[string]*pendingApproval
	pendOrd      []string
	sseClients      map[string]chan []byte
	execDisplays    map[string]*execDisplay
	profileSessions map[string]string
	profileLocks    map[string]*sync.Mutex
	jobs            map[string]*execJob
	nextSeq         atomic.Uint64
}

func New(deps Deps) *Module {
	sp := filepath.Join(deps.ConfigDir, "mcp.json")
	s, _ := loadOrInitSettings(sp)
	return &Module{
		deps:            deps,
		settingsPath:    sp,
		activity:        newActivityStore(),
		settings:        s,
		pending:         map[string]*pendingApproval{},
		sseClients:      map[string]chan []byte{},
		execDisplays:    map[string]*execDisplay{},
		profileSessions: map[string]string{},
		profileLocks:    map[string]*sync.Mutex{},
		jobs:            map[string]*execJob{},
	}
}

func (m *Module) ID() string           { return "mcp" }
func (m *Module) Name() string         { return "MCP Server" }
func (m *Module) DefaultEnabled() bool { return false }

func (m *Module) moduleOn(id string) bool {
	return m.deps.IsModuleEnabled == nil || m.deps.IsModuleEnabled(id)
}

// NotifyToolsChanged broadcasts a notifications/tools/list_changed event to all connected SSE clients.
func (m *Module) NotifyToolsChanged() {
	raw := []byte(`{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}`)
	m.mu.Lock()
	for _, ch := range m.sseClients {
		select {
		case ch <- raw:
		default:
		}
	}
	m.mu.Unlock()
}

func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return nil
	}
	port := m.settings.Port
	if port <= 0 {
		port = DefaultPort
	}
	m.mu.Unlock()

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("mcp: listen 127.0.0.1:%d: %w", port, err)
	}

	srv := &http.Server{Handler: m.routes()}
	m.mu.Lock()
	m.ln = ln
	m.srv = srv
	m.listenAddr = ln.Addr().String()
	m.running = true
	if m.deps.Terms != nil {
		m.unsubTap = m.deps.Terms.AddTap(nil, func(sessionID string) {
			m.forgetSessionProfile(sessionID)
			m.activity.markClosed(sessionID)
			m.emitActivity()
			m.emitStatus()
		})
	}
	m.mu.Unlock()

	go func() { _ = srv.Serve(ln) }()
	m.emitStatus()
	m.emitActivity()
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return nil
	}
	m.running = false
	srv := m.srv
	ln := m.ln
	unsub := m.unsubTap
	m.srv = nil
	m.ln = nil
	m.unsubTap = nil
	m.listenAddr = ""
	// Deny any pending approvals so blocked HTTP handlers unblock immediately.
	for id, pa := range m.pending {
		select {
		case pa.ch <- ApprovalDecision{Decision: DecisionDeny, Note: "MCP server stopped"}:
		default:
		}
		delete(m.pending, id)
	}
	m.pendOrd = nil
	for id, ch := range m.sseClients {
		close(ch)
		delete(m.sseClients, id)
	}
	disps := make([]*execDisplay, 0, len(m.execDisplays))
	for k, d := range m.execDisplays {
		disps = append(disps, d)
		delete(m.execDisplays, k)
	}
	m.mu.Unlock()

	m.stopAllJobs()
	for _, d := range disps {
		if d != nil && d.be != nil {
			_ = d.be.Close()
		}
	}
	if unsub != nil {
		unsub()
	}
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	m.emitStatus()
	m.emitActivity()
	return nil
}

// --- UI Control & Status API ---

func (m *Module) Status() StatusSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	pats := make([]string, len(m.settings.SensitivePatterns))
	copy(pats, m.settings.SensitivePatterns)
	return StatusSnapshot{
		Running:      m.running,
		ListenAddr:   m.listenAddr,
		Mode:         m.settings.Mode,
		Paused:       m.paused,
		Token:        m.settings.Token,
		Port:         m.settings.Port,
		PendingCount: len(m.pendOrd),
		ActiveCount:  m.activity.activeCount(),
		Sensitive:    pats,
	}
}

func (m *Module) Activity() ActivitySnapshot {
	m.mu.Lock()
	pending := make([]ApprovalRequest, 0, len(m.pendOrd))
	for _, id := range m.pendOrd {
		if pa, ok := m.pending[id]; ok {
			pending = append(pending, pa.req)
		}
	}
	m.mu.Unlock()
	return m.activity.snapshot(pending)
}

func (m *Module) SetMode(mode string) error {
	if !validMode(mode) {
		return fmt.Errorf("mcp: invalid mode %q", mode)
	}
	m.mu.Lock()
	m.settings.Mode = mode
	s := m.settings
	m.mu.Unlock()
	if err := saveSettings(m.settingsPath, s); err != nil {
		return err
	}
	m.emitStatus()
	return nil
}

func (m *Module) SetPaused(paused bool) {
	m.mu.Lock()
	m.paused = paused
	if paused {
		for id, pa := range m.pending {
			select {
			case pa.ch <- ApprovalDecision{Decision: DecisionDeny, Note: "Agent control paused by user"}:
			default:
			}
			delete(m.pending, id)
		}
		m.pendOrd = nil
	}
	m.mu.Unlock()
	m.emitStatus()
	m.emitActivity()
}

func (m *Module) SetSensitivePatterns(patterns []string) error {
	var clean []string
	for _, p := range patterns {
		if t := strings.TrimSpace(p); t != "" {
			clean = append(clean, t)
		}
	}
	m.mu.Lock()
	m.settings.SensitivePatterns = clean
	s := m.settings
	m.mu.Unlock()
	if err := saveSettings(m.settingsPath, s); err != nil {
		return err
	}
	m.emitStatus()
	return nil
}

func (m *Module) RegenerateToken() (string, error) {
	tok := newRandomHex(24)
	m.mu.Lock()
	m.settings.Token = tok
	s := m.settings
	m.mu.Unlock()
	if err := saveSettings(m.settingsPath, s); err != nil {
		return "", err
	}
	m.emitStatus()
	return tok, nil
}

func (m *Module) ClearActivity() {
	m.activity.clear()
	m.emitActivity()
	m.emitStatus()
}

// ResolveApproval answers a pending approval request from the UI.
// decision is "approve", "deny", or "custom" (with user's alternative note).
func (m *Module) ResolveApproval(id, decision, note string) error {
	m.mu.Lock()
	pa, ok := m.pending[id]
	if !ok {
		m.mu.Unlock()
		return errors.New("mcp: approval request not found")
	}
	delete(m.pending, id)
	for i, oid := range m.pendOrd {
		if oid == id {
			m.pendOrd = append(m.pendOrd[:i], m.pendOrd[i+1:]...)
			break
		}
	}
	m.mu.Unlock()

	select {
	case pa.ch <- ApprovalDecision{Decision: decision, Note: strings.TrimSpace(note)}:
	default:
	}
	m.emitStatus()
	m.emitActivity()
	return nil
}

func (m *Module) emitStatus() {
	if m.deps.Emit != nil {
		m.deps.Emit.Emit("mcp:status", m.Status())
	}
}

func (m *Module) emitActivity() {
	if m.deps.Emit != nil {
		m.deps.Emit.Emit("mcp:activity", m.Activity())
	}
}

// --- HTTP + SSE MCP Transport ---

func (m *Module) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", m.handleMCPHTTP)
	mux.HandleFunc("/sse", m.handleSSE)
	mux.HandleFunc("/message", m.handleSSEMessage)
	mux.HandleFunc("/api/call", m.handleAPICall)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		m.mu.Lock()
		tok := m.settings.Token
		m.mu.Unlock()
		auth := req.Header.Get("Authorization")
		if auth != "Bearer "+tok && req.URL.Query().Get("token") != tok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, req)
	})
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (m *Module) handleMCPHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var r rpcRequest
	if err := json.NewDecoder(req.Body).Decode(&r); err != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error: " + err.Error()}})
		return
	}
	resp, notify := m.dispatchRPC(req.Context(), r)
	if notify {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRPC(w, resp)
}

func (m *Module) handleSSE(w http.ResponseWriter, req *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	cid := fmt.Sprintf("sse%d", m.nextSeq.Add(1))
	ch := make(chan []byte, 32)
	m.mu.Lock()
	m.sseClients[cid] = ch
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.sseClients, cid)
		m.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	_, _ = fmt.Fprintf(w, "event: endpoint\ndata: /message?sessionId=%s\n\n", cid)
	flusher.Flush()

	for {
		select {
		case msg, open := <-ch:
			if !open {
				return
			}
			_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg)
			flusher.Flush()
		case <-req.Context().Done():
			return
		}
	}
}

func (m *Module) handleSSEMessage(w http.ResponseWriter, req *http.Request) {
	cid := req.URL.Query().Get("sessionId")
	var r rpcRequest
	if err := json.NewDecoder(req.Body).Decode(&r); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	resp, notify := m.dispatchRPC(req.Context(), r)
	if notify {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	raw := marshalJSONNoEscape(resp, false)
	m.mu.Lock()
	ch := m.sseClients[cid]
	m.mu.Unlock()
	if ch != nil {
		select {
		case ch <- raw:
		default:
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRPC(w, resp)
}

func writeRPC(w http.ResponseWriter, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(resp)
}

type apiCallRequest struct {
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Client    string          `json:"client,omitempty"`
}

type apiCallResponse struct {
	OK    bool   `json:"ok"`
	Text  string `json:"text,omitempty"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

func (m *Module) handleAPICall(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var r apiCallRequest
	if err := json.NewDecoder(req.Body).Decode(&r); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write(marshalJSONNoEscape(apiCallResponse{OK: false, Error: "invalid request: " + err.Error()}, false))
		return
	}
	clientName := strings.TrimSpace(r.Client)
	if clientName == "" {
		clientName = "ternterm-cli"
	}
	data, text, isErr := m.runTool(req.Context(), r.Tool, r.Arguments, clientName)
	w.Header().Set("Content-Type", "application/json")
	if isErr {
		_, _ = w.Write(marshalJSONNoEscape(apiCallResponse{OK: false, Error: text}, false))
		return
	}
	_, _ = w.Write(marshalJSONNoEscape(apiCallResponse{OK: true, Text: text, Data: data}, false))
}

// --- JSON-RPC Method Dispatch ---

func (m *Module) dispatchRPC(ctx context.Context, r rpcRequest) (rpcResponse, bool) {
	isNotification := len(r.ID) == 0 || string(r.ID) == "null"
	switch r.Method {
	case "initialize":
		var p struct {
			ClientInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"clientInfo"`
		}
		_ = json.Unmarshal(r.Params, &p)
		if p.ClientInfo.Name != "" {
			m.mu.Lock()
			m.agentName = p.ClientInfo.Name
			m.mu.Unlock()
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      r.ID,
			Result: map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities": map[string]any{
					"tools":     map[string]any{"listChanged": true},
					"resources": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "ternterm",
					"version": version.Current().Version,
				},
				"instructions": agentInstructions(),
			},
		}, false

	case "notifications/initialized":
		return rpcResponse{}, true

	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: r.ID, Result: map[string]any{}}, false

	case "tools/list":
		return rpcResponse{JSONRPC: "2.0", ID: r.ID, Result: map[string]any{"tools": m.toolDefinitions()}}, false

	case "resources/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      r.ID,
			Result: map[string]any{
				"resources": []map[string]any{
					{
						"uri":         "ternterm://instructions",
						"name":        "Ternterm Agent Operating Guide",
						"description": "How to safely discover devices, open terminals, run commands, and collaborate with the user in Ternterm.",
						"mimeType":    "text/markdown",
					},
					{
						"uri":         "ternterm://state",
						"name":        "Ternterm Live State",
						"description": "Current connected devices and active terminal sessions.",
						"mimeType":    "application/json",
					},
				},
			},
		}, false

	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(r.Params, &p)
		switch p.URI {
		case "ternterm://instructions":
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      r.ID,
				Result: map[string]any{
					"contents": []map[string]any{{
						"uri":      p.URI,
						"mimeType": "text/markdown",
						"text":     agentInstructions(),
					}},
				},
			}, false
		case "ternterm://state":
			state := map[string]any{
				"devices":  m.safeDevices(),
				"sessions": m.safeSessions(),
			}
			raw, _ := json.MarshalIndent(state, "", "  ")
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      r.ID,
				Result: map[string]any{
					"contents": []map[string]any{{
						"uri":      p.URI,
						"mimeType": "application/json",
						"text":     string(raw),
					}},
				},
			}, false
		default:
			return rpcResponse{JSONRPC: "2.0", ID: r.ID, Error: &rpcError{Code: -32602, Message: "unknown resource: " + p.URI}}, false
		}

	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(r.Params, &p); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: r.ID, Error: &rpcError{Code: -32602, Message: err.Error()}}, false
		}
		text, isErr := m.callTool(ctx, p.Name, p.Arguments)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      r.ID,
			Result: map[string]any{
				"content": []map[string]any{{"type": "text", "text": text}},
				"isError": isErr,
			},
		}, false

	default:
		if isNotification {
			return rpcResponse{}, true
		}
		return rpcResponse{JSONRPC: "2.0", ID: r.ID, Error: &rpcError{Code: -32601, Message: "method not found: " + r.Method}}, false
	}
}

// --- Security Gate + Activity Logging + Tool Execution ---

func (m *Module) callTool(ctx context.Context, tool string, rawArgs json.RawMessage) (string, bool) {
	_, text, isErr := m.runTool(ctx, tool, rawArgs, "")
	return text, isErr
}

func (m *Module) runTool(ctx context.Context, tool string, rawArgs json.RawMessage, agentOverride string) (any, string, bool) {
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage("{}")
	}
	var args map[string]any
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, "invalid arguments: " + err.Error(), true
	}

	m.mu.Lock()
	agentName := agentOverride
	if agentName == "" {
		agentName = m.agentName
	}
	if agentName == "" {
		agentName = "MCP Agent"
	}
	mode := m.settings.Mode
	paused := m.paused
	customPats := append([]string(nil), m.settings.SensitivePatterns...)
	m.mu.Unlock()

	sessionID := strArg(args, "sessionId")
	cmdPreview := summarizeCommand(tool, args)
	targetLabel := m.resolveTarget(sessionID, args)
	sensitive, sensReason := classifySensitive(tool, args, cmdPreview, customPats)
	mutating := isMutatingTool(tool, args)

	entryID := fmt.Sprintf("act%d", m.nextSeq.Add(1))
	m.activity.addEntry(ActivityEntry{
		ID:        entryID,
		Timestamp: time.Now().Unix(),
		AgentName: agentName,
		Tool:      tool,
		SessionID: sessionID,
		Target:    targetLabel,
		Command:   cmdPreview,
		Sensitive: sensitive,
		Status:    "pending",
	})
	m.emitActivity()

	// Kill switch blocks all mutating operations immediately.
	if paused && mutating {
		msg := "Agent control is currently paused by the user in Ternterm."
		m.activity.updateEntry(entryID, "denied", msg, "")
		m.emitActivity()
		return nil, msg, true
	}

	// Evaluate security policy:
	// - full-auto: allow everything
	// - semi-auto: prompt on sensitive actions
	// - manual: prompt on every mutating action
	needApproval := (mode == ModeManual && mutating) || (mode == ModeSemiAuto && sensitive)
	if needApproval {
		reason := sensReason
		if reason == "" {
			reason = "Manual approval mode enabled"
		}
		dec, err := m.requestApproval(ctx, ApprovalRequest{
			ID:        entryID,
			Timestamp: time.Now().Unix(),
			AgentName: agentName,
			Tool:      tool,
			SessionID: sessionID,
			Target:    targetLabel,
			Command:   cmdPreview,
			Reason:    reason,
			Sensitive: sensitive,
		})
		if err != nil {
			m.activity.updateEntry(entryID, "denied", err.Error(), "")
			m.emitActivity()
			return nil, "Approval cancelled: " + err.Error(), true
		}
		switch dec.Decision {
		case DecisionApprove:
			// proceed
		case DecisionCustom:
			note := dec.Note
			if note == "" {
				note = "Please use an alternative approach."
			}
			msg := "User declined this action and provided alternative instructions: " + note
			m.activity.updateEntry(entryID, "custom", msg, note)
			m.emitActivity()
			return nil, msg, false
		default:
			msg := "Action denied by user."
			if dec.Note != "" {
				msg += " Reason: " + dec.Note
			}
			m.activity.updateEntry(entryID, "denied", msg, dec.Note)
			m.emitActivity()
			return nil, msg, true
		}
	}

	res, err := m.execTool(ctx, tool, args, agentName, entryID)
	if err != nil {
		m.activity.updateEntry(entryID, "error", err.Error(), "")
		m.emitActivity()
		return nil, err.Error(), true
	}

	// Track session activity for send/connect operations.
	if sessionID != "" && m.deps.Terms != nil {
		if info, ok := m.deps.Terms.Get(sessionID); ok {
			cmd := ""
			if tool == "send_input" {
				cmd = cmdPreview
			}
			m.activity.touchSession(info.ID, info.Kind, info.Title, info.Machine, agentName, false, cmd)
		}
	}
	detail := ""
	if resMap, ok := res.(map[string]any); ok {
		if code, ok := resMap["exitCode"]; ok {
			detail = fmt.Sprintf("exit=%v", code)
		}
	}
	m.activity.updateEntry(entryID, "ok", detail, "")
	m.emitActivity()
	m.emitStatus()

	return res, formatToolResult(tool, args, res), false
}

func (m *Module) requestApproval(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error) {
	ch := make(chan ApprovalDecision, 1)
	m.mu.Lock()
	m.pending[req.ID] = &pendingApproval{req: req, ch: ch}
	m.pendOrd = append(m.pendOrd, req.ID)
	m.mu.Unlock()

	m.emitStatus()
	m.emitActivity()

	select {
	case dec := <-ch:
		return dec, nil
	case <-ctx.Done():
		m.mu.Lock()
		delete(m.pending, req.ID)
		for i, oid := range m.pendOrd {
			if oid == req.ID {
				m.pendOrd = append(m.pendOrd[:i], m.pendOrd[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
		m.emitStatus()
		m.emitActivity()
		return ApprovalDecision{}, ctx.Err()
	}
}

func (m *Module) execTool(ctx context.Context, tool string, args map[string]any, agentName, entryID string) (any, error) {
	switch tool {
	case "discover":
		scope := strArg(args, "scope")
		if scope == "" {
			scope = "all"
		}
		profiles := func() any {
			if m.deps.Store == nil {
				return []any{}
			}
			return m.deps.Store.SSHProfiles()
		}
		switch scope {
		case "all":
			out := map[string]any{
				"sessions": m.safeSessions(),
				"profiles": profiles(),
				"devices":  m.safeDevices(),
			}
			if cliPath := detectCLIPath(); cliPath != "" {
				out["cliPath"] = cliPath
			}
			return out, nil
		case "sessions":
			return map[string]any{"sessions": m.safeSessions()}, nil
		case "profiles":
			return map[string]any{"profiles": profiles()}, nil
		case "devices":
			return map[string]any{"devices": m.safeDevices()}, nil
		default:
			return nil, fmt.Errorf("invalid scope %q (expected all, sessions, profiles, or devices)", scope)
		}

	case "open_session":
		kind := strArg(args, "kind")
		cols := intArg(args, "cols", 100)
		rows := intArg(args, "rows", 30)
		switch kind {
		case "local":
			if m.deps.Local == nil {
				return nil, errors.New("local shell module unavailable")
			}
			info, err := m.deps.Local.Open(cols, rows)
			if err != nil {
				return nil, err
			}
			m.announceOpened(info, "local:"+info.ID, "", "", agentName)
			return info, nil

		case "ssh":
			if m.deps.SSH == nil {
				return nil, errors.New("SSH module unavailable")
			}
			_, hasSSHPort := args["sshPort"]
			opts := sshterm.Options{
				ProfileID: strArg(args, "target"),
				Name:      strArg(args, "name"),
				Host:      strArg(args, "host"),
				Port:      intArg(args, "sshPort", 22),
				User:      strArg(args, "user"),
				Auth:      strArg(args, "auth"),
				KeyPath:   strArg(args, "keyPath"),
				Cols:      cols,
				Rows:      rows,
			}
			if opts.ProfileID != "" && m.deps.Store != nil {
				p, found, err := m.findSSHProfile(opts.ProfileID)
				if err != nil {
					return nil, err
				}
				if found {
					opts.ProfileID = p.ID
					if opts.Host == "" {
						opts.Host = p.Host
					}
					if (!hasSSHPort || opts.Port == 0) && p.Port != 0 {
						opts.Port = p.Port
					}
					if opts.User == "" {
						opts.User = p.User
					}
					if opts.Auth == "" {
						opts.Auth = p.Auth
					}
					if opts.KeyPath == "" {
						opts.KeyPath = p.KeyPath
					}
					if opts.Name == "" {
						opts.Name = p.Name
					}
					opts.ProxyCommand = p.ProxyCommand
				}
			}
			res, err := m.deps.SSH.Connect(opts)
			if err != nil {
				return nil, err
			}
			if res.HostKey != nil {
				return nil, fmt.Errorf("SSH host key verification required for %s (fingerprint %s); please trust this host manually in Ternterm first", res.HostKey.Host, res.HostKey.Fingerprint)
			}
			if res.Session != nil {
				if opts.ProfileID != "" {
					m.recordProfileSession(opts.ProfileID, res.Session.ID)
				}
				m.announceOpened(*res.Session, res.Session.ID, "", "", agentName)
			}
			return res.Session, nil

		case "serial":
			if m.deps.Serial == nil {
				return nil, errors.New("serial module unavailable")
			}
			port := strArg(args, "target")
			if port == "" {
				return nil, errors.New("target (serial port) is required")
			}
			opts := serialconsole.Defaults(port)
			if b := intArg(args, "baud", 0); b > 0 {
				opts.Baud = b
			}
			info, err := m.deps.Serial.Open(opts)
			if err != nil {
				return nil, err
			}
			m.announceOpened(info, "", port, "", agentName)
			return info, nil

		case "adb":
			if m.deps.ADB == nil {
				return nil, errors.New("ADB module unavailable")
			}
			serial := strArg(args, "target")
			if serial == "" {
				return nil, errors.New("target (ADB serial) is required")
			}
			info, err := m.deps.ADB.OpenShell(serial, cols, rows)
			if err != nil {
				return nil, err
			}
			m.announceOpened(info, "adb:"+serial, serial, "", agentName)
			return info, nil

		default:
			return nil, fmt.Errorf("invalid session kind %q (expected local, ssh, serial, or adb)", kind)
		}

	case "close_session":
		sid := strArg(args, "sessionId")
		if sid == "" {
			return nil, errors.New("sessionId is required")
		}
		var err error
		sid, err = m.resolveSessionTarget(sid, agentName, false)
		if err != nil {
			return nil, err
		}
		if err := m.deps.Terms.Close(sid); err != nil {
			return nil, err
		}
		return map[string]any{"closed": sid}, nil

	case "exec":
		target := strArg(args, "target")
		if target == "" {
			return nil, errors.New("target is required")
		}
		command := strArg(args, "command")
		if boolArg(args, "background", false) {
			return m.startBackgroundExec(target, command, strArg(args, "cwd"), intArg(args, "timeoutMs", 0), intArg(args, "maxBytes", 0), agentName, entryID)
		}
		timeoutMs := intArg(args, "timeoutMs", 30000)
		maxBytes := intArg(args, "maxBytes", 65536)
		rawAnsi := boolArg(args, "rawAnsi", false)
		killOnTimeout := boolArg(args, "killOnTimeout", false)
		return m.execSyncOrDetach(ctx, target, command, strArg(args, "cwd"), timeoutMs, maxBytes, rawAnsi, killOnTimeout, agentName, entryID)

	case "exec_job":
		return m.execJobTool(ctx, args)

	case "send_input":
		sid := strArg(args, "sessionId")
		if sid == "" {
			return nil, errors.New("sessionId is required")
		}
		var err error
		sid, err = m.resolveSessionTarget(sid, agentName, true)
		if err != nil {
			return nil, err
		}
		text := strArg(args, "text")
		hexStr := strArg(args, "hex")
		enter := boolArg(args, "enter", false)
		if text == "" && hexStr == "" && !enter {
			return nil, errors.New("either text or hex is required (or enter: true to press Enter)")
		}
		if hexStr != "" {
			if text != "" {
				return nil, errors.New("specify either text or hex, not both")
			}
			if enter {
				return nil, errors.New("enter only works with text; add 0D to hex instead")
			}
			cleaned := strings.Map(func(c rune) rune {
				if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ':' || c == '-' {
					return -1
				}
				return c
			}, hexStr)
			raw, err := hex.DecodeString(cleaned)
			if err != nil {
				return nil, fmt.Errorf("invalid hex: %w", err)
			}
			if err := m.deps.Terms.WriteBytes(sid, raw); err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "bytes": len(raw)}, nil
		}
		note := sendInputNote(text, enter)
		if enter {
			// The text may already end in a newline: press Enter only once.
			text = strings.TrimSuffix(strings.TrimSuffix(text, "\n"), "\r") + "\r"
		}
		cursorBefore, err := m.deps.Terms.Cursor(sid)
		if err != nil {
			return nil, err
		}
		opts := terminal.DefaultWriteOptions()
		opts.NormalizeNewlines = boolArg(args, "normalizeNewlines", true)
		if err := m.deps.Terms.WritePaced(ctx, sid, text, opts); err != nil {
			return nil, err
		}
		resp := map[string]any{"ok": true, "sessionId": sid, "cursor": cursorBefore}
		if note != "" {
			resp["note"] = note
		}
		if waitPat := strArg(args, "waitPattern"); waitPat != "" {
			isRegex := boolArg(args, "regex", true)
			timeoutMs := intArg(args, "timeoutMs", 10000)
			res, err := m.deps.Terms.ExpectSince(ctx, sid, &cursorBefore, waitPat, isRegex, time.Duration(timeoutMs)*time.Millisecond)
			if err != nil {
				if note != "" && errors.Is(err, terminal.ErrTimeout) {
					return nil, fmt.Errorf("%w. %s", err, note)
				}
				return nil, err
			}
			resp["matched"] = res.Matched
			resp["line"] = res.Line
			if len(res.Groups) > 0 {
				resp["groups"] = res.Groups
			}
			resp["nextCursor"] = res.Cursor
			resp["output"] = res.Output
		} else if idleMs := intArg(args, "idleMs", 0); idleMs > 0 {
			timeoutMs := intArg(args, "timeoutMs", 10000)
			res, idleReached, err := m.deps.Terms.WaitIdleSince(ctx, sid, &cursorBefore, time.Duration(idleMs)*time.Millisecond, time.Duration(timeoutMs)*time.Millisecond, 500, 32768)
			if err != nil {
				return nil, err
			}
			resp["nextCursor"] = res.NextCursor
			resp["idleReached"] = idleReached
			out := strings.Join(res.Lines, "\n")
			if res.CurrentLine != "" {
				if out != "" {
					out += "\n"
				}
				out += res.CurrentLine
			}
			resp["output"] = out
		}
		return resp, nil

	case "read_output":
		sid := strArg(args, "sessionId")
		var err error
		sid, err = m.resolveSessionTarget(sid, agentName, true)
		if err != nil {
			return nil, err
		}
		since := uint64PtrArg(args, "sinceCursor")
		if waitPat := strArg(args, "waitPattern"); waitPat != "" {
			isRegex := boolArg(args, "regex", true)
			timeoutMs := intArg(args, "timeoutMs", 10000)
			res, err := m.deps.Terms.ExpectSince(ctx, sid, since, waitPat, isRegex, time.Duration(timeoutMs)*time.Millisecond)
			if err != nil {
				return nil, err
			}
			return res, nil
		}
		lines := intArg(args, "lines", 50)
		maxBytes := intArg(args, "maxBytes", 32768)
		if idleMs := intArg(args, "idleMs", 0); idleMs > 0 {
			timeoutMs := intArg(args, "timeoutMs", 10000)
			res, idleReached, err := m.deps.Terms.WaitIdleSince(ctx, sid, since, time.Duration(idleMs)*time.Millisecond, time.Duration(timeoutMs)*time.Millisecond, lines, maxBytes)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"sessionId":   sid,
				"lines":       res.Lines,
				"cursor":      res.Cursor,
				"nextCursor":  res.NextCursor,
				"truncated":   res.Truncated,
				"currentLine": res.CurrentLine,
				"idleReached": idleReached,
			}, nil
		}
		res, err := m.deps.Terms.ReadSince(sid, since, lines, maxBytes)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"sessionId":   sid,
			"lines":       res.Lines,
			"cursor":      res.Cursor,
			"nextCursor":  res.NextCursor,
			"truncated":   res.Truncated,
			"currentLine": res.CurrentLine,
		}, nil

	case "fs_op":
		fsID := strArg(args, "fsId")
		if fsID != "local" && !strings.HasPrefix(fsID, "local:") && !strings.HasPrefix(fsID, "adb:") {
			var err error
			fsID, err = m.resolveSessionTarget(fsID, agentName, true)
			if err != nil {
				return nil, err
			}
		}
		action := strArg(args, "action")
		path := strArg(args, "path")
		switch action {
		case "list":
			return m.execFSList(fsID, path)
		case "read":
			return m.execFSReadText(fsID, path)
		case "write":
			return m.execFSWriteText(fsID, path, strArg(args, "content"))
		case "remove":
			return m.execFSRemove(fsID, path)
		default:
			return nil, fmt.Errorf("invalid fs_op action %q (expected list, read, write, or remove)", action)
		}

	case "fs_transfer":
		fsID := strArg(args, "fsId")
		if fsID != "local" && !strings.HasPrefix(fsID, "local:") && !strings.HasPrefix(fsID, "adb:") {
			var err error
			fsID, err = m.resolveSessionTarget(fsID, agentName, true)
			if err != nil {
				return nil, err
			}
		}
		dir := strArg(args, "direction")
		localPath := strArg(args, "localPath")
		remotePath := strArg(args, "remotePath")
		switch dir {
		case "upload":
			return m.execFSUpload(ctx, fsID, localPath, remotePath)
		case "download":
			return m.execFSDownload(ctx, fsID, remotePath, localPath, boolArg(args, "overwrite", false))
		default:
			return nil, fmt.Errorf("invalid fs_transfer direction %q (expected upload or download)", dir)
		}

	case "ssh_forward":
		if !m.moduleOn("sshfwd") || m.deps.SSHFwd == nil {
			return nil, errors.New("SSH forward module unavailable")
		}
		switch action := strArg(args, "action"); action {
		case "list":
			sid := strArg(args, "sessionId")
			if sid != "" {
				resolved, err := m.resolveSessionTarget(sid, agentName, false)
				if err != nil {
					return map[string]any{"tunnels": []any{}}, nil
				}
				sid = resolved
			}
			return map[string]any{"tunnels": m.deps.SSHFwd.List(sid)}, nil
		case "add":
			sid, err := m.resolveSessionTarget(strArg(args, "sessionId"), agentName, true)
			if err != nil {
				return nil, err
			}
			rule := config.ForwardRule{
				Name:       strArg(args, "name"),
				Kind:       strArg(args, "kind"),
				BindHost:   strArg(args, "bindHost"),
				BindPort:   intArg(args, "bindPort", 0),
				TargetHost: strArg(args, "targetHost"),
				TargetPort: intArg(args, "targetPort", 0),
			}
			return m.deps.SSHFwd.Add(sid, rule)
		case "remove":
			id := strArg(args, "id")
			if err := m.deps.SSHFwd.Remove(id); err != nil {
				return nil, err
			}
			return map[string]any{"removed": id}, nil
		default:
			return nil, fmt.Errorf("invalid ssh_forward action %q (expected list, add, or remove)", action)
		}

	case "script":
		if !m.moduleOn("scripts") || m.deps.Scripts == nil {
			return nil, errors.New("scripts module unavailable")
		}
		switch action := strArg(args, "action"); action {
		case "list":
			list, err := m.deps.Scripts.List()
			if err != nil {
				return nil, err
			}
			return map[string]any{"scripts": list}, nil
		case "run":
			sid, err := m.resolveSessionTarget(strArg(args, "sessionId"), agentName, true)
			if err != nil {
				return nil, err
			}
			return m.deps.Scripts.Run(sid, strArg(args, "script"), strArg(args, "mode"))
		case "stop":
			runID := strArg(args, "runId")
			if err := m.deps.Scripts.StopRun(runID); err != nil {
				return nil, err
			}
			return map[string]any{"stopped": runID}, nil
		default:
			return nil, fmt.Errorf("invalid script action %q (expected list, run, or stop)", action)
		}

	case "sysmon_sample":
		if !m.moduleOn("sysmon") || m.deps.SysMon == nil {
			return nil, errors.New("sysmon module unavailable")
		}
		sid := strArg(args, "sessionId")
		if sid != "local" {
			var err error
			sid, err = m.resolveSessionTarget(sid, agentName, true)
			if err != nil {
				return nil, err
			}
		}
		return m.deps.SysMon.Sample(sid)

	default:
		return nil, fmt.Errorf("unknown tool: %s", tool)
	}
}

func (m *Module) announceOpened(info terminal.Info, fsID, deviceID, parentSessionID, agentName string) {
	m.activity.touchSession(info.ID, info.Kind, info.Title, info.Machine, agentName, true, "")
	if m.deps.Emit != nil {
		m.deps.Emit.Emit("term:opened", OpenedEvent{
			Info:            info,
			FSID:            fsID,
			DeviceID:        deviceID,
			ParentSessionID: parentSessionID,
			Origin:          "agent",
			AgentName:       agentName,
		})
	}
}

func clampExecLimits(timeoutMs, maxBytes int) (time.Duration, int) {
	if timeoutMs <= 0 {
		timeoutMs = 30000
	}
	if timeoutMs > 300000 {
		timeoutMs = 300000
	}
	if maxBytes <= 0 {
		maxBytes = 65536
	}
	if maxBytes > 1024*1024 {
		maxBytes = 1024 * 1024
	}
	return time.Duration(timeoutMs) * time.Millisecond, maxBytes
}

type cappedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rem := c.max - c.buf.Len()
	if rem <= 0 {
		c.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		c.truncated = true
		_, _ = c.buf.Write(p[:rem])
		return len(p), nil
	}
	return c.buf.Write(p)
}

func (c *cappedBuffer) result() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String(), c.truncated
}

func (m *Module) execSSH(ctx context.Context, sid, command string, timeoutMs, maxBytes int, agentName, entryID string) (any, error) {
	if m.deps.SSH == nil {
		return nil, errors.New("SSH module unavailable")
	}
	if sid == "" {
		return nil, errors.New("sessionId is required")
	}
	if command == "" {
		return nil, errors.New("command is required")
	}
	client, err := m.deps.SSH.Client(sid)
	if err != nil {
		return nil, err
	}
	timeout, maxB := clampExecLimits(timeoutMs, maxBytes)
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	targetLabel := sid
	machine := sid
	if m.deps.Terms != nil {
		if info, ok := m.deps.Terms.Get(sid); ok {
			if info.Title != "" {
				targetLabel = info.Title
			}
			if info.Machine != "" {
				machine = info.Machine
			}
		}
	}
	disp, dispID := m.ensureExecDisplay("ssh:"+sid, "AI Exec · "+targetLabel, machine, agentName, sid, "")
	if dispID != "" {
		m.activity.setEntrySessionID(entryID, dispID)
	}

	start := time.Now()
	sess, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer sess.Close()

	stdout := &cappedBuffer{max: maxB}
	stderr := &cappedBuffer{max: maxB}
	outTarget := io.Writer(stdout)
	errTarget := io.Writer(stderr)
	if disp != nil {
		disp.WriteHeader("exec", targetLabel, command)
		outTarget = io.MultiWriter(stdout, disp.StdoutWriter())
		errTarget = io.MultiWriter(stderr, disp.StderrWriter())
	}
	outW := newUTF8LineWriter(outTarget)
	errW := newUTF8LineWriter(errTarget)
	sess.Stdout = outW
	sess.Stderr = errW

	stop := context.AfterFunc(execCtx, func() {
		_ = sess.Signal(ssh.SIGKILL)
		_ = sess.Close()
	})
	defer stop()

	runErr := sess.Run(command)
	_ = outW.Flush()
	_ = errW.Flush()
	durationMs := time.Since(start).Milliseconds()
	exitCode := 0
	timedOut := false
	if runErr != nil {
		if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			timedOut = true
			exitCode = -1
		} else if ee, ok := runErr.(*ssh.ExitError); ok {
			exitCode = ee.ExitStatus()
		} else if execCtx.Err() != nil {
			if disp != nil {
				disp.WriteFooter(-1, false, durationMs)
			}
			return nil, execCtx.Err()
		} else {
			if disp != nil {
				disp.WriteFooter(-1, false, durationMs)
			}
			return nil, runErr
		}
	}
	if disp != nil {
		disp.WriteFooter(exitCode, timedOut, durationMs)
	}
	outStr, outTrunc := stdout.result()
	errStr, errTrunc := stderr.result()
	return map[string]any{
		"target":          sid,
		"exitCode":        exitCode,
		"stdout":          outStr,
		"stderr":          errStr,
		"stdoutTruncated": outTrunc,
		"stderrTruncated": errTrunc,
		"timedOut":        timedOut,
		"durationMs":      durationMs,
	}, nil
}

func (m *Module) execADB(ctx context.Context, serial, command string, timeoutMs, maxBytes int, agentName, entryID string) (any, error) {
	if m.deps.ADB == nil {
		return nil, errors.New("ADB module unavailable")
	}
	if serial == "" {
		return nil, errors.New("serial is required")
	}
	if command == "" {
		return nil, errors.New("command is required")
	}
	timeout, maxB := clampExecLimits(timeoutMs, maxBytes)
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	disp, dispID := m.ensureExecDisplay("adb:"+serial, "AI Exec · adb "+serial, "adb:"+serial, agentName, "", serial)
	if dispID != "" {
		m.activity.setEntrySessionID(entryID, dispID)
	}
	var outW, errW io.Writer
	if disp != nil {
		disp.WriteHeader("exec", serial, command)
		outW = disp.StdoutWriter()
		errW = disp.StderrWriter()
	}

	start := time.Now()
	res, err := m.deps.ADB.ExecStream(execCtx, serial, command, maxB, outW, errW)
	if err != nil {
		if disp != nil {
			disp.WriteFooter(-1, false, time.Since(start).Milliseconds())
		}
		return nil, err
	}
	if disp != nil {
		disp.WriteFooter(res.ExitCode, res.TimedOut, res.DurationMs)
	}
	return map[string]any{
		"target":          "adb:" + serial,
		"exitCode":        res.ExitCode,
		"stdout":          res.Stdout,
		"stderr":          res.Stderr,
		"stdoutTruncated": res.StdoutTruncated,
		"stderrTruncated": res.StderrTruncated,
		"timedOut":        res.TimedOut,
		"durationMs":      res.DurationMs,
	}, nil
}

func (m *Module) execLocal(ctx context.Context, command, cwd string, timeoutMs, maxBytes int, agentName, entryID string) (any, error) {
	if command == "" {
		return nil, errors.New("command is required")
	}
	timeout, maxB := clampExecLimits(timeoutMs, maxBytes)
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	disp, dispID := m.ensureExecDisplay("local", "AI Exec · local", "local", agentName, "", "")
	if dispID != "" {
		m.activity.setEntrySessionID(entryID, dispID)
	}

	start := time.Now()
	cmd, cleanup, err := buildLocalCommand(execCtx, command, cwd)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	stdout := &cappedBuffer{max: maxB}
	stderr := &cappedBuffer{max: maxB}
	outTarget := io.Writer(stdout)
	errTarget := io.Writer(stderr)
	if disp != nil {
		disp.WriteHeader("exec", "local", command)
		outTarget = io.MultiWriter(stdout, disp.StdoutWriter())
		errTarget = io.MultiWriter(stderr, disp.StderrWriter())
	}
	outW := newUTF8LineWriter(outTarget)
	errW := newUTF8LineWriter(errTarget)
	cmd.Stdout = outW
	cmd.Stderr = errW

	runErr := cmd.Run()
	_ = outW.Flush()
	_ = errW.Flush()
	durationMs := time.Since(start).Milliseconds()
	exitCode := 0
	timedOut := false
	if runErr != nil {
		if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			timedOut = true
			exitCode = -1
		} else if ee, ok := runErr.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else if execCtx.Err() != nil {
			if disp != nil {
				disp.WriteFooter(-1, false, durationMs)
			}
			return nil, execCtx.Err()
		} else {
			if disp != nil {
				disp.WriteFooter(-1, false, durationMs)
			}
			return nil, runErr
		}
	}
	if disp != nil {
		disp.WriteFooter(exitCode, timedOut, durationMs)
	}
	outStr, outTrunc := stdout.result()
	errStr, errTrunc := stderr.result()
	return map[string]any{
		"target":          "local",
		"exitCode":        exitCode,
		"stdout":          outStr,
		"stderr":          errStr,
		"stdoutTruncated": outTrunc,
		"stderrTruncated": errTrunc,
		"timedOut":        timedOut,
		"durationMs":      durationMs,
	}, nil
}

func requireAbsLocalPath(p string, allowDriveRoot bool) error {
	if allowDriveRoot && runtime.GOOS == "windows" && (p == "/" || p == `\`) {
		return nil
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("local path must be absolute: %q", p)
	}
	return nil
}

func (m *Module) execFSList(fsID, dir string) (any, error) {
	switch {
	case fsID == "local" || strings.HasPrefix(fsID, "local:"):
		if m.deps.Local == nil {
			return nil, errors.New("local module unavailable")
		}
		if err := requireAbsLocalPath(dir, true); err != nil {
			return nil, err
		}
		return m.deps.Local.List(dir)
	case strings.HasPrefix(fsID, "adb:"):
		if m.deps.ADB == nil {
			return nil, errors.New("ADB module unavailable")
		}
		return m.deps.ADB.List(strings.TrimPrefix(fsID, "adb:"), dir)
	default:
		if m.deps.SFTP == nil {
			return nil, errors.New("SFTP module unavailable")
		}
		return m.deps.SFTP.List(fsID, dir)
	}
}

func (m *Module) execFSReadText(fsID, p string) (any, error) {
	switch {
	case fsID == "local" || strings.HasPrefix(fsID, "local:"):
		if m.deps.Local == nil {
			return nil, errors.New("local module unavailable")
		}
		if err := requireAbsLocalPath(p, false); err != nil {
			return nil, err
		}
		return m.deps.Local.ReadText(p)
	case strings.HasPrefix(fsID, "adb:"):
		if m.deps.ADB == nil {
			return nil, errors.New("ADB module unavailable")
		}
		return m.deps.ADB.ReadText(strings.TrimPrefix(fsID, "adb:"), p)
	default:
		if m.deps.SFTP == nil {
			return nil, errors.New("SFTP module unavailable")
		}
		return m.deps.SFTP.ReadText(fsID, p)
	}
}

func (m *Module) execFSWriteText(fsID, p, content string) (any, error) {
	tf := textfile.TextFile{Path: p, Content: content}
	switch {
	case fsID == "local" || strings.HasPrefix(fsID, "local:"):
		if m.deps.Local == nil {
			return nil, errors.New("local module unavailable")
		}
		if err := requireAbsLocalPath(p, false); err != nil {
			return nil, err
		}
		return m.deps.Local.WriteText(tf, true)
	case strings.HasPrefix(fsID, "adb:"):
		if m.deps.ADB == nil {
			return nil, errors.New("ADB module unavailable")
		}
		return m.deps.ADB.WriteText(strings.TrimPrefix(fsID, "adb:"), tf, true)
	default:
		if m.deps.SFTP == nil {
			return nil, errors.New("SFTP module unavailable")
		}
		return m.deps.SFTP.WriteText(fsID, sftpfs.TextFile{Path: p, Content: content}, true)
	}
}

func (m *Module) execFSRemove(fsID, p string) (any, error) {
	var err error
	switch {
	case fsID == "local" || strings.HasPrefix(fsID, "local:"):
		if m.deps.Local == nil {
			return nil, errors.New("local module unavailable")
		}
		if err := requireAbsLocalPath(p, false); err != nil {
			return nil, err
		}
		err = m.deps.Local.Remove(p)
	case strings.HasPrefix(fsID, "adb:"):
		if m.deps.ADB == nil {
			return nil, errors.New("ADB module unavailable")
		}
		err = m.deps.ADB.Remove(strings.TrimPrefix(fsID, "adb:"), p)
	default:
		if m.deps.SFTP == nil {
			return nil, errors.New("SFTP module unavailable")
		}
		err = m.deps.SFTP.Remove(fsID, p)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"removed": p}, nil
}

func (m *Module) execFSUpload(ctx context.Context, fsID, localPath, remotePath string) (any, error) {
	if strings.TrimSpace(fsID) == "" {
		return nil, errors.New("fsId is required")
	}
	if strings.TrimSpace(localPath) == "" {
		return nil, errors.New("localPath is required")
	}
	if strings.TrimSpace(remotePath) == "" {
		return nil, errors.New("remotePath is required")
	}
	if err := requireAbsLocalPath(localPath, false); err != nil {
		return nil, err
	}
	switch {
	case fsID == "local" || strings.HasPrefix(fsID, "local:"):
		if m.deps.Local == nil {
			return nil, errors.New("local module unavailable")
		}
		if err := requireAbsLocalPath(remotePath, false); err != nil {
			return nil, err
		}
		return m.deps.Local.UploadPath(ctx, localPath, remotePath)
	case strings.HasPrefix(fsID, "adb:"):
		if m.deps.ADB == nil {
			return nil, errors.New("ADB module unavailable")
		}
		return m.deps.ADB.UploadPath(ctx, strings.TrimPrefix(fsID, "adb:"), localPath, remotePath)
	default:
		if m.deps.SFTP == nil {
			return nil, errors.New("SFTP module unavailable")
		}
		return m.deps.SFTP.UploadPath(ctx, fsID, localPath, remotePath)
	}
}

func (m *Module) execFSDownload(ctx context.Context, fsID, remotePath, localDir string, overwrite bool) (any, error) {
	if strings.TrimSpace(fsID) == "" {
		return nil, errors.New("fsId is required")
	}
	if strings.TrimSpace(remotePath) == "" {
		return nil, errors.New("remotePath is required")
	}
	if strings.TrimSpace(localDir) == "" {
		return nil, errors.New("localDir is required")
	}
	if err := requireAbsLocalPath(localDir, false); err != nil {
		return nil, err
	}
	switch {
	case fsID == "local" || strings.HasPrefix(fsID, "local:"):
		if m.deps.Local == nil {
			return nil, errors.New("local module unavailable")
		}
		if err := requireAbsLocalPath(remotePath, false); err != nil {
			return nil, err
		}
		return m.deps.Local.DownloadPath(ctx, remotePath, localDir, overwrite)
	case strings.HasPrefix(fsID, "adb:"):
		if m.deps.ADB == nil {
			return nil, errors.New("ADB module unavailable")
		}
		return m.deps.ADB.DownloadPath(ctx, strings.TrimPrefix(fsID, "adb:"), remotePath, localDir, overwrite)
	default:
		if m.deps.SFTP == nil {
			return nil, errors.New("SFTP module unavailable")
		}
		return m.deps.SFTP.DownloadPath(ctx, fsID, remotePath, localDir, overwrite)
	}
}

func (m *Module) safeDevices() []device.Device {
	if m.deps.Devices == nil {
		return nil
	}
	return m.deps.Devices.All()
}

func (m *Module) safeSessions() []terminal.SessionSnapshot {
	if m.deps.Terms == nil {
		return nil
	}
	all := m.deps.Terms.ListDetailed()
	out := make([]terminal.SessionSnapshot, 0, len(all))
	for _, s := range all {
		if s.Kind == "exec" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (m *Module) resolveTarget(sessionID string, args map[string]any) string {
	if sessionID != "" && m.deps.Terms != nil {
		if info, ok := m.deps.Terms.Get(sessionID); ok {
			return fmt.Sprintf("%s (%s)", info.Title, info.Kind)
		}
		return sessionID
	}
	for _, k := range []string{"target", "fsId", "script", "host", "id"} {
		if v := strArg(args, k); v != "" {
			return v
		}
	}
	return ""
}

func summarizeCommand(tool string, args map[string]any) string {
	switch tool {
	case "send_input":
		if h := strArg(args, "hex"); h != "" {
			return "HEX: " + h
		}
		if strArg(args, "text") == "" && boolArg(args, "enter", false) {
			return "(Enter)"
		}
		return strings.TrimRight(strArg(args, "text"), "\r\n")
	case "exec":
		return strings.TrimRight(strArg(args, "command"), "\r\n")
	case "exec_job":
		if jid := strArg(args, "jobId"); jid != "" {
			return fmt.Sprintf("%s %s", strArg(args, "action"), jid)
		}
		return strArg(args, "action")
	case "open_session":
		switch strArg(args, "kind") {
		case "local":
			return "local shell"
		case "ssh":
			if t := strArg(args, "target"); t != "" {
				return "ssh profile:" + t
			}
			return fmt.Sprintf("ssh %s@%s", strArg(args, "user"), strArg(args, "host"))
		case "serial":
			return fmt.Sprintf("serial %s @ %d", strArg(args, "target"), intArg(args, "baud", 115200))
		case "adb":
			return "adb shell " + strArg(args, "target")
		default:
			return strArg(args, "kind")
		}
	case "close_session":
		return "close " + strArg(args, "sessionId")
	case "fs_op":
		return fmt.Sprintf("%s %s", strArg(args, "action"), strArg(args, "path"))
	case "fs_transfer":
		if strArg(args, "direction") == "download" {
			return fmt.Sprintf("%s -> %s", strArg(args, "remotePath"), strArg(args, "localPath"))
		}
		return fmt.Sprintf("%s -> %s", strArg(args, "localPath"), strArg(args, "remotePath"))
	case "ssh_forward":
		action := strArg(args, "action")
		switch action {
		case "add":
			return fmt.Sprintf("add %s :%d -> %s:%d", strArg(args, "kind"), intArg(args, "bindPort", 0), strArg(args, "targetHost"), intArg(args, "targetPort", 0))
		case "remove":
			return "remove " + strArg(args, "id")
		default:
			return action
		}
	case "script":
		action := strArg(args, "action")
		switch action {
		case "run":
			return "run " + strArg(args, "script")
		case "stop":
			return "stop " + strArg(args, "runId")
		default:
			return action
		}
	default:
		return ""
	}
}

// sendInputNote tells an agent why its text may not have run. Small models
// often forget Enter, or write the two characters \n instead of a newline.
// The text is still typed exactly as given.
func sendInputNote(text string, enter bool) string {
	if strings.HasSuffix(text, `\n`) || strings.HasSuffix(text, `\r`) {
		return "The text ends with a literal backslash and letter, which was typed as is. To press Enter, leave it out and set enter: true."
	}
	if enter || text == "" || strings.ContainsFunc(text, unicode.IsControl) {
		return "" // submitted, or a key such as Ctrl+C or an arrow
	}
	return "Enter was not pressed, so the text is typed but not submitted. To submit it, call send_input with only enter: true."
}

func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func intArg(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return def
	}
}

func uint64PtrArg(args map[string]any, key string) *uint64 {
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	var u uint64
	switch n := v.(type) {
	case float64:
		if n < 0 {
			return nil
		}
		u = uint64(n)
	case int:
		if n < 0 {
			return nil
		}
		u = uint64(n)
	case int64:
		if n < 0 {
			return nil
		}
		u = uint64(n)
	case uint64:
		u = n
	default:
		return nil
	}
	return &u
}

func boolArg(args map[string]any, key string, def bool) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

// --- Stdio Bridge (`ternterm --mcp-stdio`) ---

// RunStdioBridge bridges newline-delimited MCP JSON-RPC on stdin/stdout to the
// running Ternterm instance's local MCP HTTP endpoint using settings from
// <configDir>/mcp.json.
func RunStdioBridge(configDir string, in io.Reader, out io.Writer) error {
	settingsPath := filepath.Join(configDir, "mcp.json")
	s, err := loadOrInitSettings(settingsPath)
	if err != nil {
		return err
	}

	watchCtx, cancelWatch := context.WithCancel(context.Background())
	defer cancelWatch()

	client := &http.Client{Timeout: 0} // tool calls may wait for user approval or expect
	serverGone := make(chan struct{})

	// Watch the running Ternterm MCP server via /sse so the stdio bridge exits
	// automatically when the GUI (or MCP module) stops.
	go func() {
		cur := s
		for {
			if watchCtx.Err() != nil {
				return
			}
			cur = reloadBridgeSettings(settingsPath, cur)
			sseURL := fmt.Sprintf("http://127.0.0.1:%d/sse", cur.Port)
			req, reqErr := http.NewRequestWithContext(watchCtx, http.MethodGet, sseURL, nil)
			if reqErr == nil {
				req.Header.Set("Authorization", "Bearer "+cur.Token)
				resp, doErr := client.Do(req)
				if doErr == nil && resp.StatusCode == http.StatusOK {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
					if watchCtx.Err() == nil {
						close(serverGone)
					}
					return
				}
				if resp != nil {
					_ = resp.Body.Close()
				}
			}
			timer := time.NewTimer(1 * time.Second)
			select {
			case <-watchCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()

	linesCh := make(chan []byte)
	scanDone := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			trimmed := bytes.TrimSpace(sc.Bytes())
			if len(trimmed) == 0 {
				continue
			}
			line := append([]byte(nil), trimmed...)
			select {
			case linesCh <- line:
			case <-watchCtx.Done():
				return
			}
		}
		scanDone <- sc.Err()
	}()

	for {
		select {
		case <-serverGone:
			return nil
		case err := <-scanDone:
			return err
		case line := <-linesCh:
			s = reloadBridgeSettings(settingsPath, s)
			endpoint := fmt.Sprintf("http://127.0.0.1:%d/mcp", s.Port)
			req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(line))
			if err != nil {
				continue
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+s.Token)
			resp, err := client.Do(req)
			if err != nil {
				// Return a clean JSON-RPC error so MCP clients know Ternterm MCP isn't enabled/running.
				var orig rpcRequest
				_ = json.Unmarshal(line, &orig)
				if len(orig.ID) > 0 && string(orig.ID) != "null" {
					errResp, _ := json.Marshal(rpcResponse{
						JSONRPC: "2.0",
						ID:      orig.ID,
						Error:   &rpcError{Code: -32000, Message: "Cannot reach Ternterm MCP server (" + endpoint + "). Please open Ternterm and enable the MCP Server module."},
					})
					_, _ = out.Write(append(errResp, '\n'))
				}
				continue
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			body = bytes.TrimSpace(body)
			if len(body) > 0 {
				_, _ = out.Write(append(body, '\n'))
			}
		}
	}
}

func reloadBridgeSettings(path string, fallback Settings) Settings {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fallback
	}
	var next Settings
	if err := json.Unmarshal(raw, &next); err != nil {
		return fallback
	}
	if next.Port <= 0 || next.Port > 65535 {
		next.Port = fallback.Port
	}
	if next.Token == "" {
		next.Token = fallback.Token
	}
	return next
}

// DefaultConfigDir matches internal/config's user config directory.
func DefaultConfigDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return "."
	}
	return filepath.Join(base, "Ternterm")
}

func (m *Module) toolDefinitions() []map[string]any {
	obj := func(props map[string]any, req ...string) map[string]any {
		m := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			m["required"] = req
		}
		return m
	}
	s := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	e := func(desc string, vals ...string) map[string]any {
		return map[string]any{"type": "string", "enum": vals, "description": desc}
	}
	i := func(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }
	b := func(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }

	tools := []map[string]any{
		{
			"name":        "discover",
			"description": "Discover open terminal sessions (with state, cols/rows, cursor, idleMs, altScreen, currentLine, promptHint), saved SSH profiles (no passwords), and connected Serial/ADB devices.",
			"inputSchema": obj(map[string]any{
				"scope": e("What to return (default 'all')", "all", "sessions", "profiles", "devices"),
			}),
		},
		{
			"name":        "open_session",
			"description": "Open a new local, SSH (prefer saved profileId/name in target), Serial Console, or ADB shell terminal tab.",
			"inputSchema": obj(map[string]any{
				"kind":    e("Session type", "local", "ssh", "serial", "adb"),
				"target":  s("SSH profileId/name, Serial port (e.g. COM3 or /dev/ttyUSB0), or ADB device serial"),
				"baud":    i("Serial baud rate (default 115200)"),
				"host":    s("SSH hostname/IP when not using a saved profile"),
				"sshPort": i("SSH port (default 22)"),
				"user":    s("SSH username"),
				"keyPath": s("SSH private key path"),
			}, "kind"),
		},
		{
			"name":        "close_session",
			"description": "Close an open terminal session (by sessionId or saved SSH profile name).",
			"inputSchema": obj(map[string]any{
				"sessionId": s("Terminal session ID or saved SSH profile name"),
			}, "sessionId"),
		},
		{
			"name":        "exec",
			"description": "Execute a non-interactive command (no PTY) on 'local' (PowerShell 5.1 on Windows, sh elsewhere), 'adb:<serial>', an open SSH '<sessionId>', or a saved SSH profile name/ID (auto-connects if not open). If a sync command exceeds timeoutMs, it automatically detaches into a background job (returning partial output and jobId) unless killOnTimeout is true. Set background: true to return immediately with a jobId. ANSI codes are stripped by default and long outputs keep head+tail.",
			"inputSchema": obj(map[string]any{
				"target":        s("Execution target: 'local', 'adb:<serial>', open SSH '<sessionId>', or saved SSH profile name/ID"),
				"command":       s("Shell command to run"),
				"cwd":           s("Optional working directory (local only)"),
				"background":    b("Run in background and return immediately with a jobId (default false; no 5-minute timeout cap)"),
				"timeoutMs":     i("Timeout in ms (sync: default 30000, max 300000, auto-detaches into background job on expiry; background: optional, 0 = no timeout)"),
				"maxBytes":      i("Max stdout/stderr bytes each (default 65536 sync with head+tail truncation, 1048576 background)"),
				"rawAnsi":       b("Preserve raw ANSI escape sequences instead of stripping them (default false)"),
				"killOnTimeout": b("Kill sync command on timeoutMs instead of auto-detaching to background (default false)"),
			}, "target", "command"),
		},
		{
			"name":        "exec_job",
			"description": "Inspect, wait for, list, or kill background jobs started with exec(background: true) or auto-detached on sync timeout. Supports incremental byte-offset output reads while the command is still running.",
			"inputSchema": obj(map[string]any{
				"action":       e("Job action", "list", "read", "wait", "kill"),
				"jobId":        s("Background job ID (required for read, wait, kill)"),
				"stdoutOffset": i("Byte offset to read new stdout from (default 0)"),
				"stderrOffset": i("Byte offset to read new stderr from (default 0)"),
				"maxBytes":     i("Max bytes per stream to return (default 65536)"),
				"timeoutMs":    i("For read: optional wait up to N ms for new output (default 0). For wait: max time to wait for completion (default 30000, max 300000)"),
				"rawAnsi":      b("Preserve raw ANSI escape sequences instead of stripping them (default false)"),
			}, "action"),
		},
		{
			"name":        "send_input",
			"description": "Send text (set enter: true to press Enter after it and run the command; multi-line is chunked and paced; returns pre-write cursor and optionally waits for waitPattern or idleMs) or raw hex bytes (e.g. 'AA 55 01') to an open terminal session or saved SSH profile (auto-connects if not open).",
			"inputSchema": obj(map[string]any{
				"sessionId":         s("Terminal session ID or saved SSH profile name/ID"),
				"text":              s("Text to type (mutually exclusive with hex)"),
				"enter":             b("Press Enter after the text, or on its own without text (default false)"),
				"hex":               s("Raw hex bytes to send (mutually exclusive with text)"),
				"normalizeNewlines": b("Convert CRLF/LF to CR for text (default true)"),
				"waitPattern":       s("Optional pattern to wait for after sending text (race-free from pre-write cursor; prefer regex: true with line anchors like ^MARKER$)"),
				"idleMs":            i("Optional wait until output arrives and stays idle for N ms (useful for Serial/interactive consoles without a fixed prompt)"),
				"regex":             b("Treat waitPattern as regex (default true)"),
				"timeoutMs":         i("Wait timeout in ms (default 10000)"),
			}, "sessionId"),
		},
		{
			"name":        "read_output",
			"description": "Read cleaned output lines from a terminal session (or saved SSH profile), wait until output matches waitPattern, or wait until output settles via idleMs (pass sinceCursor from send_input for race-free incremental reads/waits).",
			"inputSchema": obj(map[string]any{
				"sessionId":   s("Terminal session ID or saved SSH profile name/ID"),
				"sinceCursor": i("Optional cursor offset to read/scan only new output after"),
				"waitPattern": s("Optional substring or regex pattern to wait for (prefer regex: true with line anchors like ^MARKER$)"),
				"idleMs":      i("Optional wait until output arrives and stays idle for N ms (useful for Serial/interactive consoles without a fixed prompt)"),
				"regex":       b("Treat waitPattern as regex (default true)"),
				"timeoutMs":   i("Wait timeout in ms (default 10000)"),
				"lines":       i("Max number of lines when reading without waitPattern (default 50, max 500)"),
				"maxBytes":    i("Max bytes to return when reading without waitPattern (default 32768)"),
			}, "sessionId"),
		},
		{
			"name":        "fs_op",
			"description": "List a directory or read/write/remove a text file or directory on local ('local'), SFTP ('<sessionId>' or saved SSH profile name/ID, auto-connects if not open), or ADB ('adb:<serial>').",
			"inputSchema": obj(map[string]any{
				"fsId":    s("Filesystem ID ('local', '<sessionId>', saved SSH profile name/ID, or 'adb:<serial>')"),
				"action":  e("Filesystem operation", "list", "read", "write", "remove"),
				"path":    s("Directory or file path"),
				"content": s("File contents (required for action='write')"),
			}, "fsId", "action", "path"),
		},
		{
			"name":        "fs_transfer",
			"description": "Stream-upload or download a file, binary, or folder with live progress in Ternterm's transfer queue.",
			"inputSchema": obj(map[string]any{
				"fsId":       s("Filesystem ID ('local', '<sessionId>', saved SSH profile name/ID, or 'adb:<serial>')"),
				"direction":  e("Transfer direction", "upload", "download"),
				"localPath":  s("Local source file/folder (upload) or local destination directory (download)"),
				"remotePath": s("Remote destination path (upload) or remote source file/folder (download)"),
				"overwrite":  b("Overwrite existing local file/folder on download instead of auto-renaming to 'name (1)' (default false)"),
			}, "fsId", "direction", "localPath", "remotePath"),
		},
	}

	if m.moduleOn("sshfwd") {
		tools = append(tools, map[string]any{
			"name":        "ssh_forward",
			"description": "List, add (-L/-R/-D), or remove SSH port forwards.",
			"inputSchema": obj(map[string]any{
				"action":     e("Port forward action", "list", "add", "remove"),
				"sessionId":  s("SSH session ID or saved SSH profile name/ID (optional filter for list, required for add; auto-connects on add)"),
				"id":         s("Tunnel ID (required for remove)"),
				"name":       s("Tunnel label (for add)"),
				"kind":       e("Forward kind (for add)", "local", "remote", "dynamic"),
				"bindHost":   s("Bind host (for add)"),
				"bindPort":   i("Bind port (for add)"),
				"targetHost": s("Target host (for add)"),
				"targetPort": i("Target port (for add)"),
			}, "action"),
		})
	}

	if m.moduleOn("scripts") {
		tools = append(tools, map[string]any{
			"name":        "script",
			"description": "List, run, or stop Ternterm user automation scripts.",
			"inputSchema": obj(map[string]any{
				"action":    e("Script action", "list", "run", "stop"),
				"sessionId": s("Terminal session ID or saved SSH profile name/ID (for run; auto-connects if not open)"),
				"script":    s("Script filename (for run)"),
				"mode":      s("Execution mode: rpc or stdio (for run)"),
				"runId":     s("Script run ID (for stop)"),
			}, "action"),
		})
	}

	if m.moduleOn("sysmon") {
		tools = append(tools, map[string]any{
			"name":        "sysmon_sample",
			"description": "Sample CPU, memory, disk, and temperature metrics ('local', an SSH sessionId, or a saved SSH profile name/ID; auto-connects if not open).",
			"inputSchema": obj(map[string]any{
				"sessionId": s("'local', SSH session ID, or saved SSH profile name/ID"),
			}, "sessionId"),
		})
	}

	return tools
}
