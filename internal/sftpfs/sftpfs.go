// Package sftpfs is the "sftp" module: a remote file browser and transfer
// queue that reuses the SSH connection of an open SSH terminal tab (no
// second login).
//
// Speed: pkg/sftp is used with concurrent reads/writes (many requests in
// flight per file). Plain one-request-at-a-time SFTP is what makes many
// clients slow on high-latency links.
package sftpfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"freextern/internal/events"
)

// ClientSource gives the live SSH connection of a terminal session
// (implemented by sshterm.Module).
type ClientSource interface {
	Client(sessionID string) (*ssh.Client, error)
}

type Entry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"` // e.g. drwxr-xr-x
	ModTime int64  `json:"modTime"`
	IsDir   bool   `json:"isDir"` // true for directories and links to directories
	IsLink  bool   `json:"isLink"`
}

type conn struct {
	ssh  *ssh.Client
	sftp *sftp.Client
}

type Module struct {
	src  ClientSource
	emit events.Emitter

	mu    sync.Mutex
	ctx   context.Context
	conns map[string]*conn // by terminal session ID

	xfers *transfers
	ext   *externals
}

func New(src ClientSource, emit events.Emitter) *Module {
	m := &Module{src: src, emit: emit, conns: map[string]*conn{}}
	m.xfers = newTransfers(emit)
	m.ext = &externals{
		edits: map[string]*extEdit{},
		open:  func(string) error { return errors.New("no program to open files") },
		root:  filepath.Join(os.TempDir(), "FreeXtern", "edit"),
		delay: 400 * time.Millisecond,
	}
	return m
}

func (*Module) ID() string           { return "sftp" }
func (*Module) Name() string         { return "SFTP" }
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
	conns := m.conns
	m.conns = map[string]*conn{}
	m.mu.Unlock()
	m.xfers.cancelAll()
	m.stopAllExternal()
	for _, c := range conns {
		c.sftp.Close()
	}
	return nil
}

// client returns a cached SFTP client for the session, (re)opening it when
// the SSH connection changed or went away.
func (m *Module) client(sessionID string) (*sftp.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil {
		return nil, errors.New("SFTP module is disabled")
	}
	sc, err := m.src.Client(sessionID)
	if err != nil {
		if c, ok := m.conns[sessionID]; ok {
			c.sftp.Close()
			delete(m.conns, sessionID)
		}
		return nil, err
	}
	if c, ok := m.conns[sessionID]; ok {
		if c.ssh == sc {
			return c.sftp, nil
		}
		c.sftp.Close()
	}
	fc, err := sftp.NewClient(sc,
		sftp.UseConcurrentReads(true),
		sftp.UseConcurrentWrites(true),
		sftp.MaxConcurrentRequestsPerFile(64),
	)
	if err != nil {
		return nil, fmt.Errorf("start SFTP (does the server allow the sftp subsystem?): %w", err)
	}
	m.conns[sessionID] = &conn{ssh: sc, sftp: fc}
	return fc, nil
}

func (m *Module) appCtx() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil {
		return context.Background()
	}
	return m.ctx
}

// Home returns the remote working directory (usually the user's home).
func (m *Module) Home(sessionID string) (string, error) {
	c, err := m.client(sessionID)
	if err != nil {
		return "", err
	}
	return c.Getwd()
}

// List returns a directory's entries, directories first, then by name.
func (m *Module) List(sessionID, dir string) ([]Entry, error) {
	c, err := m.client(sessionID)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		if dir, err = c.Getwd(); err != nil {
			return nil, err
		}
	}
	infos, err := c.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(infos))
	for _, fi := range infos {
		e := Entry{
			Name:    fi.Name(),
			Path:    path.Join(dir, fi.Name()),
			Size:    fi.Size(),
			Mode:    fi.Mode().String(),
			ModTime: fi.ModTime().Unix(),
			IsDir:   fi.IsDir(),
			IsLink:  fi.Mode()&os.ModeSymlink != 0,
		}
		if e.IsLink {
			if st, err := c.Stat(e.Path); err == nil && st.IsDir() {
				e.IsDir = true
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (m *Module) Mkdir(sessionID, p string) error {
	c, err := m.client(sessionID)
	if err != nil {
		return err
	}
	return c.Mkdir(p)
}

func (m *Module) Rename(sessionID, from, to string) error {
	c, err := m.client(sessionID)
	if err != nil {
		return err
	}
	// PosixRename overwrites like `mv`; fall back for servers without the extension.
	if err := c.PosixRename(from, to); err == nil {
		return nil
	}
	return c.Rename(from, to)
}

// Remove deletes a file, or a directory with everything in it.
func (m *Module) Remove(sessionID, p string) error {
	if p == "" || p == "/" || p == "." {
		return fmt.Errorf("refusing to delete %q", p)
	}
	c, err := m.client(sessionID)
	if err != nil {
		return err
	}
	return c.RemoveAll(p)
}

// Upload queues local files/folders for upload into remoteDir.
func (m *Module) Upload(sessionID string, localPaths []string, remoteDir string) ([]string, error) {
	c, err := m.client(sessionID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, lp := range localPaths {
		ids = append(ids, m.xfers.start(m.appCtx(), sessionID, Upload, lp, path.Join(remoteDir, baseName(lp)), c))
	}
	return ids, nil
}

// Download queues remote files/folders for download into localDir.
func (m *Module) Download(sessionID string, remotePaths []string, localDir string) ([]string, error) {
	c, err := m.client(sessionID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, rp := range remotePaths {
		ids = append(ids, m.xfers.start(m.appCtx(), sessionID, Download, rp, localDir, c))
	}
	return ids, nil
}

func (m *Module) CancelTransfer(id string) { m.xfers.cancel(id) }

func (m *Module) Transfers() []Transfer { return m.xfers.list() }

func (m *Module) ClearFinished() { m.xfers.clearFinished() }

// baseName works for both Windows and POSIX local paths.
func baseName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}
