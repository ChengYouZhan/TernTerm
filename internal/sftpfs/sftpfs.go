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

	"ternterm/internal/events"
	"ternterm/internal/xfer"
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

	toolsOnce sync.Once
	toolSet   map[string]bool // see tools()
}

type Module struct {
	src  ClientSource
	emit events.Emitter

	mu    sync.Mutex
	ctx   context.Context
	conns map[string]*conn // by terminal session ID

	xfers *xfer.Queue
	ext   *externals

	sudoTmp string // where WriteTextSudo stages content ("/tmp"; tests change it)
}

func New(src ClientSource, emit events.Emitter) *Module {
	m := &Module{src: src, emit: emit, conns: map[string]*conn{}, sudoTmp: "/tmp"}
	m.xfers = xfer.NewQueue("s", emit, maxParallel)
	m.ext = &externals{
		edits: map[string]*extEdit{},
		open:  func(string) error { return errors.New("no program to open files") },
		root:  filepath.Join(os.TempDir(), "Ternterm", "edit"),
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
	m.xfers.CancelAll()
	m.stopAllExternal()
	for _, c := range conns {
		c.sftp.Close()
	}
	return nil
}

// maxParallel is how many transfers run at once (each file already has many
// SFTP requests in flight).
const maxParallel = 3

func (m *Module) client(sessionID string) (*sftp.Client, error) {
	c, err := m.conn(sessionID)
	if err != nil {
		return nil, err
	}
	return c.sftp, nil
}

// conn returns the cached SFTP connection for the session, (re)opening it
// when the SSH connection changed or went away.
func (m *Module) conn(sessionID string) (*conn, error) {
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
			return c, nil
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
	c := &conn{ssh: sc, sftp: fc}
	m.conns[sessionID] = c
	return c, nil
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
// HostnameCmd prints the machine's name. The terminal's "where am I" probe
// (frontend shellstate.ts) uses the same fallback, so the two compare.
const HostnameCmd = "hostname 2>/dev/null || uname -n"

// Hostname runs HostnameCmd over an exec channel. The file panel compares
// it with the host a terminal reports, so it never follows a terminal that
// has ssh'd on to another machine.
func (m *Module) Hostname(sessionID string) (string, error) {
	c, err := m.conn(sessionID)
	if err != nil {
		return "", err
	}
	s, err := c.ssh.NewSession()
	if err != nil {
		return "", err
	}
	defer s.Close()
	out, err := s.Output(HostnameCmd)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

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

// Remove deletes a file, or a directory with everything in it. Directories
// are removed with one `rm -rf` on the server when possible (SFTP would need
// a round trip per entry); otherwise, or if that fails, entry by entry.
func (m *Module) Remove(sessionID, p string) error {
	p = path.Clean(p)
	if p == "" || p == "/" || p == "." {
		return fmt.Errorf("refusing to delete %q", p)
	}
	c, err := m.conn(sessionID)
	if err != nil {
		return err
	}
	st, err := c.sftp.Lstat(p)
	if err != nil {
		return err
	}
	if st.IsDir() && path.IsAbs(p) && c.tools()["rm"] {
		if runRemote(m.appCtx(), c.ssh, "rm -rf "+xfer.ShQuote(p), nil, nil) == nil {
			return nil
		}
	}
	return c.sftp.RemoveAll(p)
}

// Upload queues local files/folders for upload into remoteDir.
func (m *Module) Upload(sessionID string, localPaths []string, remoteDir string) ([]string, error) {
	c, err := m.conn(sessionID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, lp := range localPaths {
		lp, dst := lp, path.Join(remoteDir, xfer.BaseName(lp))
		t := xfer.Transfer{SessionID: sessionID, Direction: xfer.Upload, Name: xfer.BaseName(lp), Src: lp, Dst: dst, Engine: engineSFTP}
		ids = append(ids, m.xfers.Start(m.appCtx(), t, func(ctx context.Context, p *xfer.Progress) error {
			return m.upload(ctx, p, c, lp, dst)
		}))
	}
	return ids, nil
}

// Download queues remote files/folders for download into localDir.
func (m *Module) Download(sessionID string, remotePaths []string, localDir string) ([]string, error) {
	c, err := m.conn(sessionID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, rp := range remotePaths {
		rp := rp
		t := xfer.Transfer{SessionID: sessionID, Direction: xfer.Download, Name: path.Base(rp), Src: rp, Dst: localDir, Engine: engineSFTP}
		ids = append(ids, m.xfers.Start(m.appCtx(), t, func(ctx context.Context, p *xfer.Progress) error {
			return m.download(ctx, p, c, rp, localDir, false)
		}))
	}
	return ids, nil
}

// UploadPath streams a local file or folder to remotePath (treating remotePath
// as a destination directory if it ends with "/" or already exists as a dir)
// and waits until the queued transfer finishes.
func (m *Module) UploadPath(ctx context.Context, sessionID, localPath, remotePath string) (Transfer, error) {
	if _, err := os.Stat(localPath); err != nil {
		return Transfer{}, err
	}
	c, err := m.conn(sessionID)
	if err != nil {
		return Transfer{}, err
	}
	dst := remotePath
	if strings.HasSuffix(remotePath, "/") {
		dst = path.Join(remotePath, xfer.BaseName(localPath))
	} else if fi, err := c.sftp.Stat(remotePath); err == nil && fi.IsDir() {
		dst = path.Join(remotePath, xfer.BaseName(localPath))
	}
	id := m.xfers.Start(m.appCtx(), Transfer{
		SessionID: sessionID,
		Direction: xfer.Upload,
		Name:      xfer.BaseName(localPath),
		Src:       localPath,
		Dst:       dst,
		Engine:    engineSFTP,
	}, func(tctx context.Context, p *xfer.Progress) error {
		return m.upload(tctx, p, c, localPath, dst)
	})
	return m.xfers.Wait(ctx, id)
}

// DownloadPath streams a remote file or folder into localDir and waits until
// the queued transfer finishes. When overwrite is true, an existing file or
// folder at the destination is replaced instead of auto-renamed.
func (m *Module) DownloadPath(ctx context.Context, sessionID, remotePath, localDir string, overwrite bool) (Transfer, error) {
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		return Transfer{}, err
	}
	c, err := m.conn(sessionID)
	if err != nil {
		return Transfer{}, err
	}
	t := xfer.Transfer{SessionID: sessionID, Direction: xfer.Download, Name: path.Base(remotePath), Src: remotePath, Dst: localDir, Engine: engineSFTP}
	id := m.xfers.Start(m.appCtx(), t, func(tctx context.Context, p *xfer.Progress) error {
		return m.download(tctx, p, c, remotePath, localDir, overwrite)
	})
	return m.xfers.Wait(ctx, id)
}

func (m *Module) CancelTransfer(id string) { m.xfers.Cancel(id) }

func (m *Module) Transfers() []Transfer { return m.xfers.List() }

func (m *Module) ClearFinished() { m.xfers.ClearFinished() }
