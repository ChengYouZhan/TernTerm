package adb

import (
	"context"
	"errors"
	"io"
	"sync"

	"ternterm/internal/device"
	"ternterm/internal/events"
	"ternterm/internal/terminal"
	"ternterm/internal/xfer"
)

const Kind = "adb"

// Module is the "adb" feature: live device list, device shells and the
// device file panel (files.go).
type Module struct {
	addr    string
	watcher *Watcher
	terms   *terminal.Manager
	xfers   *xfer.Queue

	mu        sync.Mutex
	ctx       context.Context
	toolCache map[string]map[string]bool // serial -> commands found on the device
}

func New(reg *device.Registry, terms *terminal.Manager, emit events.Emitter) *Module {
	return &Module{
		addr: DefaultAddr, watcher: NewWatcher(reg, DefaultAddr), terms: terms,
		xfers: xfer.NewQueue("a", emit, 2), toolCache: map[string]map[string]bool{},
	}
}

func (*Module) ID() string           { return "adb" }
func (*Module) Name() string         { return "ADB" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	return m.watcher.Start(ctx)
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.ctx = nil
	m.toolCache = map[string]map[string]bool{}
	m.mu.Unlock()
	m.xfers.CancelAll()
	m.terms.CloseKind(Kind)
	return m.watcher.Stop()
}

// OpenShell opens an interactive shell on the device with this serial.
func (m *Module) OpenShell(serial string, cols, rows int) (terminal.Info, error) {
	m.mu.Lock()
	ctx := m.ctx
	m.mu.Unlock()
	if ctx == nil {
		return terminal.Info{}, errors.New("ADB module is disabled")
	}
	sh, err := openShell(ctx, m.addr, serial, cols, rows)
	if err != nil {
		return terminal.Info{}, err
	}
	return m.terms.Attach(Kind, "adb "+serial, "adb:"+serial, sh), nil
}

// Exec runs a non-interactive shell command on the device via shell protocol v2,
// returning separate stdout, stderr, and exit code without touching any PTY.
func (m *Module) Exec(ctx context.Context, serial, cmd string, maxBytes int) (ExecResult, error) {
	return m.ExecStream(ctx, serial, cmd, maxBytes, nil, nil)
}

// ExecStream runs a non-interactive shell command on the device via shell protocol v2,
// streaming stdout and stderr chunks to onStdout/onStderr (when non-nil) while also
// capturing the full bounded ExecResult. Devices without shell v2 (Android < 7)
// fall back to the legacy exec:/shell: services: stderr is merged into stdout
// and the exit status comes from a marker line (see execLegacyStream).
func (m *Module) ExecStream(ctx context.Context, serial, cmd string, maxBytes int, onStdout, onStderr io.Writer) (ExecResult, error) {
	m.mu.Lock()
	baseCtx := m.ctx
	m.mu.Unlock()
	if baseCtx == nil {
		return ExecResult{}, errors.New("ADB module is disabled")
	}
	return execV2Stream(ctx, m.addr, serial, cmd, maxBytes, onStdout, onStderr)
}
