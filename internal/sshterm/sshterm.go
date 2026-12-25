// Package sshterm is the "ssh" module: interactive SSH terminal sessions with
// password / private-key auth and known_hosts verification (trust on first
// use, confirmed by the user in the UI).
package sshterm

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"ternterm/internal/config"
	"ternterm/internal/secrets"
	"ternterm/internal/terminal"
)

const Kind = "ssh"

type Options struct {
	// ProfileID, when set and Password is empty, uses the password saved in
	// the OS keychain for that profile.
	ProfileID  string `json:"profileId"`
	// Name is the optional display title for the tab and file panel; empty defaults to Host.
	Name       string `json:"name,omitempty"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	Auth       string `json:"auth"` // password | key
	Password   string `json:"password"`
	KeyPath    string `json:"keyPath"` // empty = try ~/.ssh/id_ed25519, id_ecdsa, id_rsa
	Passphrase string `json:"passphrase"`
	// ProxyCommand, when non-empty, launches a local command whose stdin/stdout
	// carry the SSH connection (e.g. "cloudflared access ssh --hostname %h").
	ProxyCommand string `json:"proxyCommand,omitempty"`
	// AcceptHostKey is the SHA256 fingerprint the user agreed to trust after
	// a HostKeyPrompt. It is only used when the host is not yet known.
	AcceptHostKey string `json:"acceptHostKey"`
	// ReplaceHostKey is the SHA256 fingerprint of a CHANGED host key the user
	// explicitly chose to trust (e.g. a re-flashed embedded board). The old
	// known_hosts entries for that host are removed.
	ReplaceHostKey string `json:"replaceHostKey"`
	Cols           int    `json:"cols"`
	Rows           int    `json:"rows"`
}

// HostKeyPrompt asks the user to confirm an unknown (or changed) host key.
type HostKeyPrompt struct {
	Host        string `json:"host"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	// Changed means the host is known with a DIFFERENT key: possible MITM,
	// or the device was reinstalled / re-flashed.
	Changed bool `json:"changed"`
	// OldFingerprints are the keys known_hosts had for this host.
	OldFingerprints []string `json:"oldFingerprints,omitempty"`
}

// ConnectResult is either a session or a host key the user must confirm.
type ConnectResult struct {
	Session *terminal.Info `json:"session,omitempty"`
	HostKey *HostKeyPrompt `json:"hostKey,omitempty"`
}

type Module struct {
	terms   *terminal.Manager
	store   *config.Store
	secrets secrets.Store
	mu      sync.Mutex
	ctx     context.Context
	clients map[string]*ssh.Client // terminal session ID -> its SSH connection
	onClose []func(sessionID string)
	khMu    sync.Mutex             // serializes known_hosts writes
	access  AccessDialer           // see SetAccessDialer; nil on the desktop
}

// OnSessionClose registers a callback fired whenever an SSH session closes.
// Other modules (like sshfwd) use it to tear down resources bound to that client.
func (m *Module) OnSessionClose(fn func(sessionID string)) {
	m.mu.Lock()
	m.onClose = append(m.onClose, fn)
	m.mu.Unlock()
}

func New(terms *terminal.Manager, store *config.Store, sec secrets.Store) *Module {
	return &Module{terms: terms, store: store, secrets: sec, clients: map[string]*ssh.Client{}}
}

// Client returns the live SSH connection behind a terminal session, so other
// features (SFTP, port forwarding) can reuse it without logging in again.
func (m *Module) Client(sessionID string) (*ssh.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.clients[sessionID]
	if !ok {
		return nil, errors.New("not an open SSH session")
	}
	return c, nil
}

func secretKey(profileID string) string { return "ssh:" + profileID }

func (*Module) ID() string           { return "ssh" }
func (*Module) Name() string         { return "SSH" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.ctx = nil
	m.mu.Unlock()
	m.terms.CloseKind(Kind)
	return nil
}

type hostKeyError struct{ prompt HostKeyPrompt }

func (e *hostKeyError) Error() string { return "host key needs confirmation" }

func (m *Module) Connect(o Options) (ConnectResult, error) {
	m.mu.Lock()
	ctx := m.ctx
	m.mu.Unlock()
	if ctx == nil {
		return ConnectResult{}, errors.New("SSH module is disabled")
	}
	if o.Host == "" || o.User == "" {
		return ConnectResult{}, errors.New("host and user are required")
	}
	if o.Port == 0 {
		o.Port = 22
	}
	if (o.Auth == "" || o.Auth == "password") && o.Password == "" && o.ProfileID != "" {
		pw, err := m.secrets.Get(secretKey(o.ProfileID))
		if errors.Is(err, secrets.ErrNotFound) {
			return ConnectResult{}, errors.New("no saved password for this session: enter it")
		}
		if err != nil {
			return ConnectResult{}, fmt.Errorf("read saved password: %w", err)
		}
		o.Password = pw
	}
	auth, err := m.authMethods(o)
	if err != nil {
		return ConnectResult{}, err
	}
	hkcb, err := m.hostKeyCallback(o.AcceptHostKey, o.ReplaceHostKey)
	if err != nil {
		return ConnectResult{}, err
	}
	addr := net.JoinHostPort(o.Host, strconv.Itoa(o.Port))
	cfg := &ssh.ClientConfig{
		User:            o.User,
		Auth:            auth,
		HostKeyCallback: hkcb,
		Timeout:         10 * time.Second,
	}

	var raw net.Conn
	var proxy *proxyConn
	if pc := strings.TrimSpace(o.ProxyCommand); pc != "" && m.access != nil {
		name, err := accessHostname(pc, o.Host, o.Port)
		if err != nil {
			return ConnectResult{}, err
		}
		if raw, err = m.access(ctx, name); err != nil {
			return ConnectResult{}, err
		}
	} else if pc != "" {
		proxy, err = dialProxyCommand(ctx, pc, o.Host, o.Port)
		if err != nil {
			return ConnectResult{}, err
		}
		raw = proxy
	} else {
		var d net.Dialer
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		raw, err = d.DialContext(dctx, "tcp", addr)
		cancel()
		if err != nil {
			return ConnectResult{}, err
		}
	}
	sc, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	if err != nil {
		raw.Close()
		var hk *hostKeyError
		if errors.As(err, &hk) {
			return ConnectResult{HostKey: &hk.prompt}, nil
		}
		if proxy != nil {
			if msg := proxy.Stderr(); msg != "" {
				return ConnectResult{}, fmt.Errorf("%w (proxy stderr: %s)", err, msg)
			}
		}
		return ConnectResult{}, err
	}
	client := ssh.NewClient(sc, chans, reqs)

	be, err := openShell(client, o.Cols, o.Rows)
	if err != nil {
		client.Close()
		return ConnectResult{}, err
	}
	title := strings.TrimSpace(o.Name)
	if title == "" {
		title = o.Host
	}
	info := m.terms.Attach(Kind, title, fmt.Sprintf("%s@%s:%d", o.User, o.Host, o.Port), be)
	m.mu.Lock()
	m.clients[info.ID] = client
	m.mu.Unlock()
	// Runs at once if the session already ended during Attach.
	be.setOnClose(func() {
		m.mu.Lock()
		delete(m.clients, info.ID)
		cbs := append([]func(string){}, m.onClose...)
		m.mu.Unlock()
		for _, cb := range cbs {
			cb(info.ID)
		}
	})
	return ConnectResult{Session: &info}, nil
}

// SaveProfile stores a connection in config.json and, if remember is set, its
// password in the OS keychain. An empty password with remember=true keeps
// the password already saved.
func (m *Module) SaveProfile(p config.SSHProfile, password string, remember bool) (config.SSHProfile, error) {
	prev := false
	for _, q := range m.store.SSHProfiles() {
		if q.ID == p.ID && p.ID != "" {
			prev = q.HasPassword
		}
	}
	p.HasPassword = prev
	p, err := m.store.SaveSSHProfile(p) // assigns an ID for new profiles
	if err != nil {
		return p, err
	}
	switch {
	case p.Auth != "" && p.Auth != "password", !remember:
		if err := m.secrets.Delete(secretKey(p.ID)); err != nil {
			return p, err
		}
		p.HasPassword = false
	case password != "":
		if err := m.secrets.Set(secretKey(p.ID), password); err != nil {
			return p, fmt.Errorf("profile saved, but the password could not be stored in the OS keychain: %w", err)
		}
		p.HasPassword = true
	}
	return m.store.SaveSSHProfile(p)
}

func (m *Module) DeleteProfile(id string) error {
	if err := m.secrets.Delete(secretKey(id)); err != nil {
		return err
	}
	return m.store.DeleteSSHProfile(id)
}

func (m *Module) knownHostsPath() (string, error) {
	p := filepath.Join(m.store.Dir(), "known_hosts")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDONLY, 0o600)
	if err != nil {
		return "", err
	}
	f.Close()
	return p, nil
}

func (m *Module) hostKeyCallback(accept, replace string) (ssh.HostKeyCallback, error) {
	path, err := m.knownHostsPath()
	if err != nil {
		return nil, err
	}
	kh, err := knownhosts.New(path)
	if err != nil {
		return nil, fmt.Errorf("known_hosts: %w", err)
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := kh(hostname, remote, key)
		var ke *knownhosts.KeyError
		if err == nil || !errors.As(err, &ke) {
			return err
		}
		fp := ssh.FingerprintSHA256(key)
		prompt := HostKeyPrompt{Host: hostname, KeyType: key.Type(), Fingerprint: fp}
		if len(ke.Want) > 0 {
			// Known host, different key: only with the user's explicit OK
			// for exactly this new key.
			if replace != "" && subtle.ConstantTimeCompare([]byte(replace), []byte(fp)) == 1 {
				return m.replaceKnownHost(path, ke.Want, hostname, remote, key)
			}
			prompt.Changed = true
			for _, w := range ke.Want {
				prompt.OldFingerprints = append(prompt.OldFingerprints, ssh.FingerprintSHA256(w.Key))
			}
			return &hostKeyError{prompt}
		}
		if accept != "" && subtle.ConstantTimeCompare([]byte(accept), []byte(fp)) == 1 {
			return m.appendKnownHost(path, hostname, remote, key)
		}
		return &hostKeyError{prompt}
	}, nil
}

func (m *Module) appendKnownHost(path, hostname string, remote net.Addr, key ssh.PublicKey) error {
	m.khMu.Lock()
	defer m.khMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	addrs := []string{knownhosts.Normalize(hostname)}
	if r := knownhosts.Normalize(remote.String()); r != addrs[0] {
		addrs = append(addrs, r)
	}
	_, err = fmt.Fprintln(f, knownhosts.Line(addrs, key))
	return err
}

// replaceKnownHost drops the known_hosts lines that held the old key(s) and
// records the new one.
func (m *Module) replaceKnownHost(path string, old []knownhosts.KnownKey, hostname string, remote net.Addr, key ssh.PublicKey) error {
	m.khMu.Lock()
	b, err := os.ReadFile(path)
	if err != nil {
		m.khMu.Unlock()
		return err
	}
	drop := map[int]bool{}
	for _, k := range old {
		if filepath.Clean(k.Filename) == filepath.Clean(path) {
			drop[k.Line] = true // 1-based
		}
	}
	lines := strings.SplitAfter(string(b), "\n")
	var keep strings.Builder
	for i, l := range lines {
		if !drop[i+1] {
			keep.WriteString(l)
		}
	}
	err = os.WriteFile(path, []byte(keep.String()), 0o600)
	m.khMu.Unlock()
	if err != nil {
		return err
	}
	return m.appendKnownHost(path, hostname, remote, key)
}

func (m *Module) authMethods(o Options) ([]ssh.AuthMethod, error) {
	switch o.Auth {
	case "", "password":
		pw := o.Password
		return []ssh.AuthMethod{
			ssh.Password(pw),
			// Many servers only allow keyboard-interactive for passwords.
			ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
				ans := make([]string, len(qs))
				for i := range ans {
					ans[i] = pw
				}
				return ans, nil
			}),
		}, nil
	case "key":
		paths := []string{o.KeyPath}
		if o.KeyPath == "" {
			home, _ := os.UserHomeDir()
			paths = nil
			for _, n := range defaultKeyNames {
				paths = append(paths, filepath.Join(home, ".ssh", n))
			}
		}
		var signers []ssh.Signer
		var lastErr error
		for _, p := range paths {
			b, err := m.readKey(p)
			if err != nil {
				if o.KeyPath != "" {
					return nil, err
				}
				continue
			}
			var s ssh.Signer
			if o.Passphrase != "" {
				s, err = ssh.ParsePrivateKeyWithPassphrase(b, []byte(o.Passphrase))
			} else {
				s, err = ssh.ParsePrivateKey(b)
			}
			var pm *ssh.PassphraseMissingError
			if errors.As(err, &pm) {
				lastErr = fmt.Errorf("%s is protected: enter its passphrase", keyLabel(p, filepath.Base(p)))
				continue
			}
			if err != nil {
				lastErr = fmt.Errorf("%s: %w", keyLabel(p, filepath.Base(p)), err)
				continue
			}
			signers = append(signers, s)
		}
		if len(signers) == 0 {
			if lastErr == nil {
				lastErr = errors.New("no private key found in ~/.ssh (id_ed25519, id_ecdsa, id_rsa)")
			}
			return nil, lastErr
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signers...)}, nil
	default:
		return nil, fmt.Errorf("unknown auth method %q", o.Auth)
	}
}

type backend struct {
	client *ssh.Client
	sess   *ssh.Session
	stdin  io.WriteCloser
	stdout io.Reader
	stop   chan struct{}

	cmu     sync.Mutex
	closed  bool
	onClose func()
}

// setOnClose registers a cleanup hook; if already closed it runs now.
func (b *backend) setOnClose(f func()) {
	b.cmu.Lock()
	if b.closed {
		b.cmu.Unlock()
		f()
		return
	}
	b.onClose = f
	b.cmu.Unlock()
}

func openShell(client *ssh.Client, cols, rows int) (*backend, error) {
	if cols <= 0 || rows <= 0 {
		cols, rows = 80, 24
	}
	sess, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		sess.Close()
		return nil, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		sess.Close()
		return nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		sess.Close()
		return nil, err
	}
	if err := sess.Shell(); err != nil {
		sess.Close()
		return nil, err
	}
	b := &backend{client: client, sess: sess, stdin: stdin, stdout: stdout, stop: make(chan struct{})}
	go b.keepalive()
	return b, nil
}

// keepalive stops idle NAT/firewalls from dropping the connection.
func (b *backend) keepalive() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-b.stop:
			return
		case <-t.C:
			if _, _, err := b.client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
				return
			}
		}
	}
}

func (b *backend) Read(p []byte) (int, error)  { return b.stdout.Read(p) }
func (b *backend) Write(p []byte) (int, error) { return b.stdin.Write(p) }

func (b *backend) Resize(cols, rows int) error { return b.sess.WindowChange(rows, cols) }

func (b *backend) Wait() error {
	err := b.sess.Wait()
	var missing *ssh.ExitMissingError
	if errors.As(err, &missing) {
		return errors.New("connection closed")
	}
	return err
}

func (b *backend) Close() error {
	b.cmu.Lock()
	if b.closed {
		b.cmu.Unlock()
		return nil
	}
	b.closed = true
	f := b.onClose
	b.cmu.Unlock()
	if f != nil {
		f()
	}
	close(b.stop)
	b.sess.Close()
	return b.client.Close()
}
