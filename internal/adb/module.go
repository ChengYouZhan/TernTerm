package adb

import (
	"context"
	"errors"
	"sync"

	"freextern/internal/device"
	"freextern/internal/terminal"
)

const Kind = "adb"

// Module is the "adb" feature: live device list + device shells.
// (File transfer via the sync protocol comes next.)
type Module struct {
	addr    string
	watcher *Watcher
	terms   *terminal.Manager
	mu      sync.Mutex
	ctx     context.Context
}

func New(reg *device.Registry, terms *terminal.Manager) *Module {
	return &Module{addr: DefaultAddr, watcher: NewWatcher(reg, DefaultAddr), terms: terms}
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
	m.mu.Unlock()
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
	return m.terms.Attach(Kind, "adb "+serial, sh), nil
}
