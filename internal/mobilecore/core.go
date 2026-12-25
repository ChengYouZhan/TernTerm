// Package mobilecore is the backend of the Android app: the desktop's SSH,
// profile and history modules behind a small JSON API. The Kotlin shell
// forwards calls from the WebView to Call, and events back through Host.
package mobilecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"

	"ternterm/internal/backup"
	"ternterm/internal/cfaccess"
	"ternterm/internal/config"
	"ternterm/internal/history"
	"ternterm/internal/secrets"
	"ternterm/internal/sshterm"
	"ternterm/internal/terminal"
	"ternterm/internal/version"
)

// EventAccessLogin carries the Cloudflare Access login URL, or "" when the
// login is over.
const EventAccessLogin = "access:login"

// Host is what the core needs from the platform.
type Host interface {
	secrets.Sealer
	// Emit sends an event to the UI; payload is JSON. It may block to slow
	// down a session that prints faster than the UI can draw.
	Emit(name, payload string)
	// OpenURL shows a page in the user's own browser.
	OpenURL(url string) error
	// SetActive reports how many sessions and connection attempts exist, so
	// the app is kept running in the background only while it is needed.
	SetActive(n int)
}

type Core struct {
	host    Host
	ctx     context.Context
	stop    context.CancelFunc
	store   *config.Store
	terms   *terminal.Manager
	ssh     *sshterm.Module
	history *history.Module
	backup  *backup.Service
	screens *screens

	mu          sync.Mutex
	connecting  int
	live        map[string]bool
	cancelLogin context.CancelFunc
	activeMu    sync.Mutex // keeps SetActive calls in order

	handlers map[string]handler
}

// New opens (or creates) the app's data in dir and starts the modules.
func New(dir string, host Host) (*Core, error) {
	store, err := config.OpenPath(filepath.Join(dir, "config.json"))
	if err != nil {
		return nil, err
	}
	c := &Core{host: host, store: store, live: map[string]bool{}}
	c.ctx, c.stop = context.WithCancel(context.Background())
	c.screens = newScreens(host.Emit, c.sessionEnded)
	c.terms = terminal.NewManager(c.screens)
	c.terms.OnAttach(c.sessionStarted)
	sec := secrets.NewSealed(filepath.Join(dir, "secrets.json"), host)
	c.ssh = sshterm.New(c.terms, store, sec)
	access := &cfaccess.Client{Tokens: sec, OpenBrowser: c.openLogin}
	c.ssh.SetAccessDialer(func(ctx context.Context, hostname string) (net.Conn, error) {
		return c.dialAccess(ctx, access, hostname)
	})
	c.history = history.New(filepath.Join(dir, "history.json"), c.screens)
	c.backup = backup.New(store, c.history)
	if err := c.ssh.Start(c.ctx); err != nil {
		return nil, err
	}
	if err := c.history.Start(c.ctx); err != nil {
		return nil, err
	}
	c.handlers = c.routes()
	return c, nil
}

// Close ends every session.
func (c *Core) Close() {
	c.stop()
	_ = c.ssh.Stop()
	_ = c.history.Stop()
}

// --- keeping the app alive ---

func (c *Core) update(f func()) {
	c.activeMu.Lock()
	defer c.activeMu.Unlock()
	c.mu.Lock()
	f()
	n := c.connecting + len(c.live)
	c.mu.Unlock()
	c.host.SetActive(n)
}

func (c *Core) sessionStarted(i terminal.Info) {
	c.screens.add(i)
	c.update(func() { c.live[i.ID] = true })
}

func (c *Core) sessionEnded(id string) { c.update(func() { delete(c.live, id) }) }

func (c *Core) connect(o sshterm.Options) (sshterm.ConnectResult, error) {
	c.update(func() { c.connecting++ })
	defer c.update(func() { c.connecting-- })
	return c.ssh.Connect(o)
}

// --- Cloudflare Access login ---

func (c *Core) dialAccess(ctx context.Context, a *cfaccess.Client, hostname string) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.mu.Lock()
	if c.cancelLogin != nil {
		c.mu.Unlock()
		return nil, errors.New("another Cloudflare Access connection is still waiting")
	}
	c.cancelLogin = cancel
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.cancelLogin = nil
		c.mu.Unlock()
		c.screens.Emit(EventAccessLogin, "")
	}()
	return a.Dial(ctx, hostname)
}

func (c *Core) openLogin(url string) error {
	c.screens.Emit(EventAccessLogin, url)
	return c.host.OpenURL(url)
}

func (c *Core) stopLogin() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancelLogin != nil {
		c.cancelLogin()
	}
}

// --- profiles and import ---

func (c *Core) deleteProfile(id string) error {
	keyPath := ""
	for _, p := range c.store.SSHProfiles() {
		if p.ID == id {
			keyPath = p.KeyPath
		}
	}
	if err := c.ssh.DeleteProfile(id); err != nil {
		return err
	}
	return c.ssh.ForgetUnusedKey(keyPath)
}

// ImportSummary tells the user what was imported and what still needs work.
type ImportSummary struct {
	backup.Summary
	// NeedKey counts sessions whose private key must be added on this device
	// (backups never contain keys).
	NeedKey int `json:"needKey"`
}

// importBackup merges a desktop backup. Appearance settings stay as they are
// on this device, and so do private keys already added here.
func (c *Core) importBackup(raw string) (ImportSummary, error) {
	b, err := backup.Parse([]byte(raw))
	if err != nil {
		return ImportSummary{}, err
	}
	b.UI = config.UIConfig{}
	b.SerialPresets = nil
	keys := map[string]string{}
	for _, p := range c.store.SSHProfiles() {
		if strings.HasPrefix(p.KeyPath, sshterm.StoredKeyPrefix) {
			keys[p.ID] = p.KeyPath
		}
	}
	var sum ImportSummary
	for i := range b.SSHProfiles {
		p := &b.SSHProfiles[i]
		if p.Auth != "key" {
			continue
		}
		// A desktop key path means nothing here.
		p.KeyPath = keys[p.ID]
		if p.KeyPath == "" {
			sum.NeedKey++
		}
	}
	sum.Summary, err = c.backup.Apply(b, true)
	return sum, err
}

// --- calls from the UI ---

type handler func(args []json.RawMessage) (any, error)

func arg[T any](args []json.RawMessage, i int) (T, error) {
	var v T
	if i >= len(args) {
		return v, fmt.Errorf("missing argument %d", i+1)
	}
	if err := json.Unmarshal(args[i], &v); err != nil {
		return v, fmt.Errorf("argument %d: %w", i+1, err)
	}
	return v, nil
}

func fn0[R any](f func() (R, error)) handler {
	return func([]json.RawMessage) (any, error) { return f() }
}

func fn1[A, R any](f func(A) (R, error)) handler {
	return func(args []json.RawMessage) (any, error) {
		a, err := arg[A](args, 0)
		if err != nil {
			return nil, err
		}
		return f(a)
	}
}

func fn2[A, B, R any](f func(A, B) (R, error)) handler {
	return func(args []json.RawMessage) (any, error) {
		a, err := arg[A](args, 0)
		if err != nil {
			return nil, err
		}
		b, err := arg[B](args, 1)
		if err != nil {
			return nil, err
		}
		return f(a, b)
	}
}

type none struct{}

type size struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

type saveRequest struct {
	Profile  config.SSHProfile `json:"profile"`
	Password string            `json:"password"`
	Remember bool              `json:"remember"`
}

func (c *Core) routes() map[string]handler {
	return map[string]handler{
		"Version":     fn0(func() (version.Info, error) { return version.Current(), nil }),
		"UISettings":  fn0(func() (config.UIConfig, error) { return c.store.UI(), nil }),
		"SetUI":       fn1(func(u config.UIConfig) (none, error) { return none{}, c.store.SetUI(u) }),
		"Profiles":    fn0(func() ([]config.SSHProfile, error) { return c.store.SSHProfiles(), nil }),
		"SaveProfile": fn1(func(r saveRequest) (config.SSHProfile, error) { return c.saveProfile(r) }),
		"DeleteProfile": fn1(func(id string) (none, error) {
			return none{}, c.deleteProfile(id)
		}),
		"ImportBackup": fn1(c.importBackup),
		"ImportKey":    fn1(func(pem string) (string, error) { return c.ssh.ImportKey([]byte(pem)) }),
		"Connect":      fn1(c.connect),
		"CancelLogin":  fn0(func() (none, error) { c.stopLogin(); return none{}, nil }),
		"Sessions":     fn0(func() ([]Session, error) { return c.screens.list(), nil }),
		"Replay":       fn1(c.screens.replay),
		"Write":        fn2(func(id, data string) (none, error) { return none{}, c.terms.Write(id, data) }),
		"Resize": fn2(func(id string, s size) (none, error) {
			return none{}, c.terms.Resize(id, s.Cols, s.Rows)
		}),
		"CloseSession": fn1(func(id string) (none, error) {
			c.screens.remove(id)
			if err := c.terms.Close(id); err != nil && !errors.Is(err, terminal.ErrNoSession) {
				return none{}, err
			}
			return none{}, nil
		}),
		"History": fn1(c.history.List),
		"HistoryAdd": fn2(func(machine, cmd string) (none, error) {
			return none{}, c.history.Add(machine, cmd)
		}),
		"HistoryPin": fn2(func(machine string, e history.Entry) (none, error) {
			return none{}, c.history.SetFavorite(machine, e.Cmd, e.Fav != 0)
		}),
		"HistoryDelete": fn2(func(machine, cmd string) (none, error) {
			return none{}, c.history.Delete(machine, cmd)
		}),
		"HistoryClear": fn1(func(machine string) (none, error) {
			return none{}, c.history.Clear(machine)
		}),
	}
}

// saveProfile also drops the profile's previous stored key when it changed.
func (c *Core) saveProfile(r saveRequest) (config.SSHProfile, error) {
	old := ""
	for _, p := range c.store.SSHProfiles() {
		if p.ID == r.Profile.ID {
			old = p.KeyPath
		}
	}
	p, err := c.ssh.SaveProfile(r.Profile, r.Password, r.Remember)
	if err != nil {
		return p, err
	}
	return p, c.ssh.ForgetUnusedKey(old)
}

// Call runs one method. args is a JSON array; the answer is a JSON object
// with "result" or "error".
func (c *Core) Call(method, args string) (out string) {
	defer func() {
		// A panic here would take the whole app and every session with it.
		if r := recover(); r != nil {
			out = reply(nil, fmt.Errorf("internal error in %s: %v", method, r))
		}
	}()
	h, ok := c.handlers[method]
	if !ok {
		return reply(nil, fmt.Errorf("unknown method %q", method))
	}
	var list []json.RawMessage
	if err := json.Unmarshal([]byte(args), &list); err != nil {
		return reply(nil, fmt.Errorf("bad arguments: %w", err))
	}
	return reply(h(list))
}

func reply(v any, err error) string {
	m := map[string]any{"result": v}
	if err != nil {
		m = map[string]any{"error": err.Error()}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return `{"error":"answer can't be encoded"}`
	}
	return string(b)
}
