// Package sshfwd is the "sshfwd" module: SSH port forwarding (Local -L,
// Remote -R, and Dynamic SOCKS5 -D) multiplexed over an open SSH session's
// *ssh.Client.
package sshfwd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"ternterm/internal/config"
	"ternterm/internal/events"
)

// EventChanged carries the full list of active tunnels ([]TunnelStatus).
const EventChanged = "sshfwd:changed"

// ClientProvider abstracts sshterm.Module so sshfwd is easy to test with fakes.
type ClientProvider interface {
	Client(sessionID string) (*ssh.Client, error)
}

type TunnelStatus struct {
	ID          string             `json:"id"`
	SessionID   string             `json:"sessionId"`
	Rule        config.ForwardRule `json:"rule"`
	State       string             `json:"state"` // listening | error | stopped
	Error       string             `json:"error,omitempty"`
	ActiveConns int64              `json:"activeConns"`
	BytesIn     int64              `json:"bytesIn"`
	BytesOut    int64              `json:"bytesOut"`
}

type tunnel struct {
	id        string
	sessionID string
	rule      config.ForwardRule
	listener  net.Listener

	mu     sync.Mutex
	state  string
	errMsg string
	closed bool
	conns  map[net.Conn]struct{}

	activeConns atomic.Int64
	bytesIn     atomic.Int64
	bytesOut    atomic.Int64
}

func (t *tunnel) snapshot() TunnelStatus {
	t.mu.Lock()
	st, msg := t.state, t.errMsg
	t.mu.Unlock()
	return TunnelStatus{
		ID:          t.id,
		SessionID:   t.sessionID,
		Rule:        t.rule,
		State:       st,
		Error:       msg,
		ActiveConns: t.activeConns.Load(),
		BytesIn:     t.bytesIn.Load(),
		BytesOut:    t.bytesOut.Load(),
	}
}

func (t *tunnel) trackConn(c net.Conn) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return false
	}
	t.conns[c] = struct{}{}
	return true
}

func (t *tunnel) untrackConn(c net.Conn) {
	t.mu.Lock()
	delete(t.conns, c)
	t.mu.Unlock()
}

func (t *tunnel) closeAll() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.state = "stopped"
	ln := t.listener
	conns := make([]net.Conn, 0, len(t.conns))
	for c := range t.conns {
		conns = append(conns, c)
	}
	t.conns = map[net.Conn]struct{}{}
	t.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
}

type Module struct {
	ssh    ClientProvider
	emit   events.Emitter
	mu     sync.Mutex
	on     bool
	seq    atomic.Uint64
	active map[string]*tunnel // tunnel ID -> tunnel
}

func New(sshMod ClientProvider, emit events.Emitter) *Module {
	return &Module{
		ssh:    sshMod,
		emit:   emit,
		active: map[string]*tunnel{},
	}
}

func (*Module) ID() string           { return "sshfwd" }
func (*Module) Name() string         { return "SSH Port Forwarding" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(context.Context) error {
	m.mu.Lock()
	m.on = true
	m.mu.Unlock()
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.on = false
	list := make([]*tunnel, 0, len(m.active))
	for _, t := range m.active {
		list = append(list, t)
	}
	m.active = map[string]*tunnel{}
	m.mu.Unlock()

	for _, t := range list {
		t.closeAll()
	}
	m.emitChanged()
	return nil
}

func normalizeRule(r config.ForwardRule) (config.ForwardRule, error) {
	r.Kind = strings.ToLower(strings.TrimSpace(r.Kind))
	r.BindHost = strings.TrimSpace(r.BindHost)
	r.TargetHost = strings.TrimSpace(r.TargetHost)
	r.Name = strings.TrimSpace(r.Name)
	if r.BindHost == "" {
		r.BindHost = "127.0.0.1"
	}
	if r.BindPort < 0 || r.BindPort > 65535 {
		return r, errors.New("bind port must be between 1 and 65535")
	}
	switch r.Kind {
	case "local", "remote":
		if r.TargetHost == "" {
			r.TargetHost = "127.0.0.1"
		}
		if r.TargetPort <= 0 || r.TargetPort > 65535 {
			return r, errors.New("target port must be between 1 and 65535")
		}
	case "dynamic":
		r.TargetHost = ""
		r.TargetPort = 0
	default:
		return r, fmt.Errorf("unknown forward kind %q (expected local, remote, or dynamic)", r.Kind)
	}
	return r, nil
}

// Add starts a new port forward bound to an open SSH session.
func (m *Module) Add(sessionID string, rule config.ForwardRule) (TunnelStatus, error) {
	m.mu.Lock()
	on := m.on
	m.mu.Unlock()
	if !on {
		return TunnelStatus{}, errors.New("SSH Port Forwarding module is disabled")
	}
	rule, err := normalizeRule(rule)
	if err != nil {
		return TunnelStatus{}, err
	}
	client, err := m.ssh.Client(sessionID)
	if err != nil {
		return TunnelStatus{}, err
	}

	bindAddr := net.JoinHostPort(rule.BindHost, strconv.Itoa(rule.BindPort))
	var ln net.Listener
	switch rule.Kind {
	case "local", "dynamic":
		ln, err = net.Listen("tcp", bindAddr)
	case "remote":
		ln, err = client.Listen("tcp", bindAddr)
	}
	if err != nil {
		return TunnelStatus{}, fmt.Errorf("listen %s: %w", bindAddr, err)
	}
	// If BindPort was 0 (OS-assigned, handy in tests), record the actual port.
	if rule.BindPort == 0 {
		if tcp, ok := ln.Addr().(*net.TCPAddr); ok {
			rule.BindPort = tcp.Port
		}
	}

	id := fmt.Sprintf("fwd-%d", m.seq.Add(1))
	if rule.ID == "" {
		rule.ID = id
	}
	t := &tunnel{
		id:        id,
		sessionID: sessionID,
		rule:      rule,
		listener:  ln,
		state:     "listening",
		conns:     map[net.Conn]struct{}{},
	}

	m.mu.Lock()
	if !m.on {
		m.mu.Unlock()
		_ = ln.Close()
		return TunnelStatus{}, errors.New("SSH Port Forwarding module is disabled")
	}
	m.active[id] = t
	m.mu.Unlock()

	go m.serve(t, client)
	m.emitChanged()
	return t.snapshot(), nil
}

func (m *Module) serve(t *tunnel, client *ssh.Client) {
	targetAddr := net.JoinHostPort(t.rule.TargetHost, strconv.Itoa(t.rule.TargetPort))
	for {
		inConn, err := t.listener.Accept()
		if err != nil {
			t.mu.Lock()
			wasClosed := t.closed
			if !wasClosed {
				t.state = "error"
				t.errMsg = err.Error()
			}
			t.mu.Unlock()
			if !wasClosed {
				m.emitChanged()
			}
			return
		}
		if !t.trackConn(inConn) {
			_ = inConn.Close()
			return
		}
		go func(c net.Conn) {
			t.activeConns.Add(1)
			defer func() {
				t.activeConns.Add(-1)
				t.untrackConn(c)
				_ = c.Close()
			}()

			var outConn net.Conn
			var dialErr error
			switch t.rule.Kind {
			case "local":
				outConn, dialErr = client.Dial("tcp", targetAddr)
			case "remote":
				outConn, dialErr = net.DialTimeout("tcp", targetAddr, 10*time.Second)
			case "dynamic":
				outConn, dialErr = handleSOCKS5(c, client.Dial)
			}
			if dialErr != nil {
				return
			}
			if !t.trackConn(outConn) {
				_ = outConn.Close()
				return
			}
			defer func() {
				t.untrackConn(outConn)
				_ = outConn.Close()
			}()

			pipe(c, outConn, &t.bytesOut, &t.bytesIn)
		}(inConn)
	}
}

func pipe(a, b net.Conn, aToB, bToA *atomic.Int64) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn, counter *atomic.Int64) {
		defer wg.Done()
		n, _ := io.Copy(dst, src)
		counter.Add(n)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}
	go cp(b, a, aToB)
	go cp(a, b, bToA)
	wg.Wait()
}

// Remove stops and removes a single tunnel by ID.
func (m *Module) Remove(id string) error {
	m.mu.Lock()
	t, ok := m.active[id]
	if ok {
		delete(m.active, id)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	t.closeAll()
	m.emitChanged()
	return nil
}

// CloseSession tears down every tunnel attached to sessionID (called when the
// owning SSH tab closes or disconnects).
func (m *Module) CloseSession(sessionID string) {
	m.mu.Lock()
	var list []*tunnel
	for id, t := range m.active {
		if t.sessionID == sessionID {
			list = append(list, t)
			delete(m.active, id)
		}
	}
	m.mu.Unlock()
	if len(list) == 0 {
		return
	}
	for _, t := range list {
		t.closeAll()
	}
	m.emitChanged()
}

// List returns active tunnels; pass sessionID="" to list across all sessions.
func (m *Module) List(sessionID string) []TunnelStatus {
	m.mu.Lock()
	out := make([]TunnelStatus, 0, len(m.active))
	for _, t := range m.active {
		if sessionID == "" || t.sessionID == sessionID {
			out = append(out, t.snapshot())
		}
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *Module) emitChanged() {
	if m.emit != nil {
		m.emit.Emit(EventChanged, m.List(""))
	}
}
