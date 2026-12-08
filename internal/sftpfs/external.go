package sftpfs

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/pkg/sftp"

	"freextern/internal/xfer"
)

// External editing: download the file to a private temp folder, open it with
// the OS default program, and upload it again every time it is saved there.

// EventEdit carries an ExternalEdit snapshot whenever its state changes.
const EventEdit = "edit:update"

type ExternalEdit struct {
	ID         string `json:"id"`
	SessionID  string `json:"sessionId"`
	RemotePath string `json:"remotePath"`
	LocalPath  string `json:"localPath"`
	// State: watching | uploading | synced | conflict | error | stopped
	State   string `json:"state"`
	Error   string `json:"error,omitempty"`
	Uploads int    `json:"uploads"`
	Updated int64  `json:"updated"`
}

// Opener opens a local file in the user's default program (osutil.OpenDefault).
type Opener func(path string) error

type extEdit struct {
	mu      sync.Mutex
	e       ExternalEdit
	base    TextFile // server size/mtime at last download/upload (Content unused)
	hash    [32]byte // local content hash at last download/upload
	watcher *fsnotify.Watcher
	stop    chan struct{}
	dir     string
}

type externals struct {
	mu    sync.Mutex
	next  atomic.Uint64
	edits map[string]*extEdit
	open  Opener
	root  string        // temp root, e.g. %TEMP%/FreeXtern/edit
	delay time.Duration // debounce for editors that write in several steps
}

func (m *Module) SetOpener(o Opener) { m.ext.open = o }

// EditExternal opens a remote file in the OS default program and keeps it in
// sync. Editing the same file again just re-opens the local copy.
func (m *Module) EditExternal(sessionID, remote string) (ExternalEdit, error) {
	x := m.ext
	x.mu.Lock()
	for _, ed := range x.edits {
		ed.mu.Lock()
		same := ed.e.SessionID == sessionID && ed.e.RemotePath == remote && ed.e.State != "stopped"
		snap := ed.e
		ed.mu.Unlock()
		if same {
			x.mu.Unlock()
			return snap, x.open(snap.LocalPath)
		}
	}
	x.mu.Unlock()

	c, err := m.client(sessionID)
	if err != nil {
		return ExternalEdit{}, err
	}
	st, err := c.Stat(remote)
	if err != nil {
		return ExternalEdit{}, err
	}
	if st.IsDir() {
		return ExternalEdit{}, fmt.Errorf("%s is a folder", remote)
	}
	id := fmt.Sprintf("e%d", x.next.Add(1))
	dir := filepath.Join(x.root, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ExternalEdit{}, err
	}
	local := filepath.Join(dir, safeLocalName(path.Base(remote)))
	if err := fetchFile(c, remote, local); err != nil {
		os.RemoveAll(dir)
		return ExternalEdit{}, err
	}
	data, err := os.ReadFile(local)
	if err != nil {
		return ExternalEdit{}, err
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return ExternalEdit{}, err
	}
	// Watch the folder, not the file: many editors save by writing a temp
	// file and renaming it over the original.
	if err := w.Add(dir); err != nil {
		w.Close()
		return ExternalEdit{}, err
	}
	ed := &extEdit{
		e: ExternalEdit{ID: id, SessionID: sessionID, RemotePath: remote, LocalPath: local,
			State: "watching", Updated: time.Now().Unix()},
		base:    TextFile{Path: remote, Size: st.Size(), ModTime: st.ModTime().Unix()},
		hash:    sha256.Sum256(data),
		watcher: w,
		stop:    make(chan struct{}),
		dir:     dir,
	}
	x.mu.Lock()
	x.edits[id] = ed
	x.mu.Unlock()
	go m.watch(ed)
	m.publishEdit(ed)
	if err := x.open(local); err != nil {
		m.setEditState(ed, "error", "could not open an editor: "+err.Error())
	}
	return ed.snapshot(), nil
}

func (ed *extEdit) snapshot() ExternalEdit {
	ed.mu.Lock()
	defer ed.mu.Unlock()
	return ed.e
}

func (m *Module) watch(ed *extEdit) {
	name := filepath.Base(ed.e.LocalPath)
	var timer *time.Timer
	fire := make(chan struct{}, 1)
	for {
		select {
		case <-ed.stop:
			if timer != nil {
				timer.Stop()
			}
			return
		case ev, ok := <-ed.watcher.Events:
			if !ok {
				return
			}
			if filepath.Base(ev.Name) != name || !ev.Has(fsnotify.Write|fsnotify.Create|fsnotify.Rename) {
				continue
			}
			if timer != nil {
				timer.Stop()
			}
			timer = time.AfterFunc(m.ext.delay, func() {
				select {
				case fire <- struct{}{}:
				default:
				}
			})
		case <-fire:
			m.syncEdit(ed, false)
		case err, ok := <-ed.watcher.Errors:
			if !ok {
				return
			}
			m.setEditState(ed, "error", err.Error())
		}
	}
}

// syncEdit uploads the local copy if it changed. Unless force, it refuses
// (state "conflict") when the server copy changed since the last sync.
func (m *Module) syncEdit(ed *extEdit, force bool) {
	data, err := os.ReadFile(ed.e.LocalPath)
	if err != nil {
		// Mid-save by the editor (file briefly missing); the next event retries.
		return
	}
	h := sha256.Sum256(data)
	ed.mu.Lock()
	unchanged := h == ed.hash && !force
	base := ed.base
	ed.mu.Unlock()
	if unchanged {
		return
	}
	m.setEditState(ed, "uploading", "")
	c, err := m.client(ed.e.SessionID)
	if err != nil {
		m.setEditState(ed, "error", err.Error())
		return
	}
	if !force {
		st, err := c.Stat(base.Path)
		if err == nil && (st.Size() != base.Size || st.ModTime().Unix() != base.ModTime) {
			m.setEditState(ed, "conflict", ErrConflict.Error())
			return
		}
	}
	f, err := c.OpenFile(base.Path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err == nil {
		_, err = f.ReadFromWithConcurrency(bytes.NewReader(data), 0)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		m.setEditState(ed, "error", err.Error())
		return
	}
	st, err := c.Stat(base.Path)
	ed.mu.Lock()
	ed.hash = h
	if err == nil {
		ed.base.Size, ed.base.ModTime = st.Size(), st.ModTime().Unix()
	}
	ed.e.Uploads++
	ed.mu.Unlock()
	m.setEditState(ed, "synced", "")
}

func (m *Module) setEditState(ed *extEdit, state, errMsg string) {
	ed.mu.Lock()
	if ed.e.State == "stopped" {
		ed.mu.Unlock()
		return
	}
	ed.e.State, ed.e.Error, ed.e.Updated = state, errMsg, time.Now().Unix()
	ed.mu.Unlock()
	m.publishEdit(ed)
}

func (m *Module) publishEdit(ed *extEdit) { m.emit.Emit(EventEdit, ed.snapshot()) }

// ResolveExternal handles a conflict: "overwrite" uploads the local copy over
// the server's; "reload" downloads the server copy and re-opens it.
func (m *Module) ResolveExternal(id, action string) error {
	ed := m.ext.get(id)
	if ed == nil {
		return errors.New("no such edit")
	}
	switch action {
	case "overwrite":
		m.syncEdit(ed, true)
		return nil
	case "reload":
		c, err := m.client(ed.e.SessionID)
		if err != nil {
			return err
		}
		if err := fetchFile(c, ed.e.RemotePath, ed.e.LocalPath); err != nil {
			return err
		}
		data, _ := os.ReadFile(ed.e.LocalPath)
		st, err := c.Stat(ed.e.RemotePath)
		if err != nil {
			return err
		}
		ed.mu.Lock()
		ed.hash = sha256.Sum256(data)
		ed.base.Size, ed.base.ModTime = st.Size(), st.ModTime().Unix()
		ed.mu.Unlock()
		m.setEditState(ed, "watching", "")
		return m.ext.open(ed.e.LocalPath)
	}
	return fmt.Errorf("unknown action %q", action)
}

// StopExternal stops syncing and deletes the local temp copy.
func (m *Module) StopExternal(id string) {
	ed := m.ext.get(id)
	if ed == nil {
		return
	}
	m.ext.mu.Lock()
	delete(m.ext.edits, id)
	m.ext.mu.Unlock()
	ed.mu.Lock()
	already := ed.e.State == "stopped"
	ed.e.State = "stopped"
	ed.mu.Unlock()
	if already {
		return
	}
	close(ed.stop)
	ed.watcher.Close()
	m.publishEdit(ed)
	// The editor may still hold the file open on Windows; best effort.
	os.RemoveAll(ed.dir)
}

func (m *Module) ExternalEdits() []ExternalEdit {
	m.ext.mu.Lock()
	defer m.ext.mu.Unlock()
	out := make([]ExternalEdit, 0, len(m.ext.edits))
	for _, ed := range m.ext.edits {
		out = append(out, ed.snapshot())
	}
	return out
}

func (m *Module) stopAllExternal() {
	m.ext.mu.Lock()
	ids := make([]string, 0, len(m.ext.edits))
	for id := range m.ext.edits {
		ids = append(ids, id)
	}
	m.ext.mu.Unlock()
	for _, id := range ids {
		m.StopExternal(id)
	}
}

func (x *externals) get(id string) *extEdit {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.edits[id]
}

// safeLocalName makes a remote file name valid on Windows too.
func safeLocalName(n string) string {
	n = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, n)
	n = strings.TrimRight(n, ". ")
	if n == "" {
		n = "file"
	}
	return n
}


// fetchFile downloads one file outside the transfer queue (no progress).
func fetchFile(c *sftp.Client, remote, local string) error {
	rf, err := c.Open(remote)
	if err != nil {
		return fmt.Errorf("%s: %w", remote, err)
	}
	defer rf.Close()
	return xfer.DownloadFile(local, func(w io.Writer) error {
		_, err := rf.WriteTo(w)
		return err
	})
}
