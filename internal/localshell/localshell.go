// Package localshell is the "local terminal" module: a shell on this machine
// attached to a pseudo-terminal (ConPTY on Windows, PTY on Linux/macOS).
package localshell

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"

	pty "github.com/aymanbagabas/go-pty"

	"ternterm/internal/config"
	"ternterm/internal/events"
	"ternterm/internal/terminal"
	"ternterm/internal/xfer"
)

const Kind = "local"

type Module struct {
	terms *terminal.Manager
	store *config.Store
	xfers *xfer.Queue
	mu    sync.Mutex
	ctx   context.Context
	on    bool
}

func New(terms *terminal.Manager, store *config.Store, emit events.Emitter) *Module {
	return &Module{
		terms: terms,
		store: store,
		xfers: xfer.NewQueue("l", emit, 3),
	}
}

func (*Module) ID() string           { return "localshell" }
func (*Module) Name() string         { return "Local Shell" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx = ctx
	m.on = true
	m.mu.Unlock()
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.ctx = nil
	m.on = false
	m.mu.Unlock()
	m.xfers.CancelAll()
	m.terms.CloseKind(Kind)
	return nil
}

// Open starts a shell and returns its terminal session.
func (m *Module) Open(cols, rows int) (terminal.Info, error) {
	m.mu.Lock()
	on := m.on
	m.mu.Unlock()
	if !on {
		return terminal.Info{}, errors.New("Local Shell module is disabled")
	}
	shell := m.store.Shell()
	if shell == "" {
		shell = DefaultShell()
	}
	p, err := pty.New()
	if err != nil {
		return terminal.Info{}, err
	}
	if cols > 0 && rows > 0 {
		_ = p.Resize(cols, rows)
	}
	cmd := p.Command(shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	if err := cmd.Start(); err != nil {
		p.Close()
		return terminal.Info{}, err
	}
	title := filepath.Base(shell)
	return m.terms.Attach(Kind, title, "local", &backend{Pty: p, cmd: cmd}), nil
}

type backend struct {
	pty.Pty
	cmd *pty.Cmd
}

func (b *backend) Resize(cols, rows int) error { return b.Pty.Resize(cols, rows) }
func (b *backend) Wait() error                 { return b.cmd.Wait() }
func (b *backend) Close() error {
	err := b.Pty.Close()
	if b.cmd != nil && b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
	}
	return err
}

// DefaultShell picks PowerShell 7 > Windows PowerShell on Windows,
// and $SHELL > bash > sh elsewhere.
func DefaultShell() string {
	if runtime.GOOS == "windows" {
		for _, c := range []string{"pwsh.exe", "powershell.exe"} {
			if p, err := exec.LookPath(c); err == nil {
				return p
			}
		}
		return "cmd.exe"
	}
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	for _, c := range []string{"bash", "sh"} {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return "/bin/sh"
}
