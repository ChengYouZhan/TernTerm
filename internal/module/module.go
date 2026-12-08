// Package module is FreeXtern's micro-kernel: every feature (local shell,
// serial, ADB, later SSH/SFTP/plugins) is a Module that can be switched on
// or off at runtime. Disabled modules are never started.
package module

import (
	"context"
	"fmt"
	"log"
	"sync"

	"freextern/internal/config"
)

type Module interface {
	ID() string
	Name() string
	// DefaultEnabled is used until the user toggles the module.
	DefaultEnabled() bool
	// Start must return quickly; long-running work goes in goroutines
	// that stop when ctx is cancelled.
	Start(ctx context.Context) error
	// Stop releases everything Start created.
	Stop() error
}

type Info struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Running bool   `json:"running"`
	Error   string `json:"error,omitempty"`
}

type entry struct {
	mod     Module
	cancel  context.CancelFunc
	running bool
	err     string
}

type Manager struct {
	mu      sync.Mutex
	store   *config.Store
	order   []string
	entries map[string]*entry
	ctx     context.Context
}

func NewManager(store *config.Store) *Manager {
	return &Manager{store: store, entries: map[string]*entry{}}
}

func (m *Manager) Register(mods ...Module) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mod := range mods {
		m.order = append(m.order, mod.ID())
		m.entries[mod.ID()] = &entry{mod: mod}
	}
}

// StartEnabled starts every enabled module. ctx is the app lifetime.
func (m *Manager) StartEnabled(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctx = ctx
	for _, id := range m.order {
		e := m.entries[id]
		if m.store.ModuleEnabled(id, e.mod.DefaultEnabled()) {
			m.startLocked(e)
		}
	}
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.order) - 1; i >= 0; i-- {
		m.stopLocked(m.entries[m.order[i]])
	}
}

func (m *Manager) Enabled(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	return ok && e.running
}

func (m *Manager) SetEnabled(id string, on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return fmt.Errorf("unknown module %q", id)
	}
	if err := m.store.SetModuleEnabled(id, on); err != nil {
		return err
	}
	if on && !e.running && m.ctx != nil {
		m.startLocked(e)
	} else if !on && e.running {
		m.stopLocked(e)
	}
	return nil
}

func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Info, 0, len(m.order))
	for _, id := range m.order {
		e := m.entries[id]
		out = append(out, Info{
			ID:      id,
			Name:    e.mod.Name(),
			Enabled: m.store.ModuleEnabled(id, e.mod.DefaultEnabled()),
			Running: e.running,
			Error:   e.err,
		})
	}
	return out
}

func (m *Manager) startLocked(e *entry) {
	ctx, cancel := context.WithCancel(m.ctx)
	if err := e.mod.Start(ctx); err != nil {
		cancel()
		e.err = err.Error()
		log.Printf("module %s: start: %v", e.mod.ID(), err)
		return
	}
	e.cancel, e.running, e.err = cancel, true, ""
}

func (m *Manager) stopLocked(e *entry) {
	if !e.running {
		return
	}
	e.cancel()
	if err := e.mod.Stop(); err != nil {
		log.Printf("module %s: stop: %v", e.mod.ID(), err)
	}
	e.running = false
}
