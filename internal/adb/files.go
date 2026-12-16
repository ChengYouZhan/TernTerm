package adb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"ternterm/internal/textfile"
	"ternterm/internal/xfer"
)

// File panel for ADB devices: browsing and transfers use the sync protocol;
// mkdir/rename/delete and folder transfers run shell commands (toybox on
// Android) through the shell v2 protocol.

// Engines shown in the UI.
const (
	engineSync = "adb-sync"
	engineTar  = "tar+adb"
)

// Entry has the same JSON shape as sftpfs.Entry so the UI shares one panel.
type Entry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime int64  `json:"modTime"`
	IsDir   bool   `json:"isDir"`
	IsLink  bool   `json:"isLink"`
}

// SessionID is how ADB transfers are tagged in "transfer:update" events.
func SessionID(serial string) string { return "adb:" + serial }

func (m *Module) live() (context.Context, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil {
		return nil, errors.New("ADB module is disabled")
	}
	return m.ctx, nil
}

func (m *Module) sync(serial string) (*syncConn, error) {
	ctx, err := m.live()
	if err != nil {
		return nil, err
	}
	return openSync(ctx, m.addr, serial)
}

func (m *Module) run(serial, cmd string, stdin io.Reader, stdout io.Writer) error {
	ctx, err := m.live()
	if err != nil {
		return err
	}
	return run(ctx, m.addr, serial, cmd, stdin, stdout)
}

// tools reports which helper commands the device shell has (probed once per
// device). Old devices without shell v2 report none.
func (m *Module) tools(serial string) map[string]bool {
	m.mu.Lock()
	t, ok := m.toolCache[serial]
	m.mu.Unlock()
	if ok {
		return t
	}
	t = map[string]bool{}
	var out bytes.Buffer
	const probe = `for t in tar du; do command -v $t >/dev/null 2>&1 && echo "has:$t"; done`
	if err := m.run(serial, probe, nil, &out); err == nil {
		for _, w := range strings.Fields(out.String()) {
			if name, ok := strings.CutPrefix(w, "has:"); ok {
				t[name] = true
			}
		}
	} else if !errors.Is(err, errNoShellV2) {
		return t // transient failure: don't cache
	}
	m.mu.Lock()
	m.toolCache[serial] = t
	m.mu.Unlock()
	return t
}

// Home is where the panel opens: shared storage if present, else "/".
// Hostname prints the device's name (see sftpfs.HostnameCmd).
func (m *Module) Hostname(serial string) (string, error) {
	var out bytes.Buffer
	if err := m.run(serial, "hostname 2>/dev/null || uname -n", nil, &out); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func (m *Module) Home(serial string) (string, error) {
	s, err := m.sync(serial)
	if err != nil {
		return "", err
	}
	defer s.Close()
	if _, err := s.stat("/sdcard"); err == nil {
		return "/sdcard", nil
	}
	return "/", nil
}

func modeString(st syncStat) string {
	m := fs.FileMode(st.Mode & 0o777)
	switch {
	case st.isDir():
		m |= fs.ModeDir
	case st.isLink():
		m |= fs.ModeSymlink
	}
	return m.String()
}

func (m *Module) List(serial, dir string) ([]Entry, error) {
	if dir == "" {
		dir = "/"
	}
	s, err := m.sync(serial)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	ents, err := s.list(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(ents))
	for _, d := range ents {
		e := Entry{
			Name: d.Name, Path: path.Join(dir, d.Name), Size: int64(d.Size),
			Mode: modeString(d.syncStat), ModTime: int64(d.MTime),
			IsDir: d.isDir(), IsLink: d.isLink(),
		}
		if e.IsLink {
			e.IsDir = s.linksToDir(e.Path)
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

func (m *Module) Mkdir(serial, p string) error {
	return m.run(serial, "mkdir "+xfer.ShQuote(p), nil, nil)
}

func (m *Module) Rename(serial, from, to string) error {
	return m.run(serial, "mv "+xfer.ShQuote(from)+" "+xfer.ShQuote(to), nil, nil)
}

// Remove deletes a file or a folder with everything in it (one `rm -rf`).
func (m *Module) Remove(serial, p string) error {
	p = path.Clean(p)
	if !path.IsAbs(p) || p == "/" {
		return fmt.Errorf("refusing to delete %q", p)
	}
	return m.run(serial, "rm -rf "+xfer.ShQuote(p), nil, nil)
}

// ---------------- built-in editor ----------------

func (m *Module) ReadText(serial, p string) (textfile.TextFile, error) {
	s, err := m.sync(serial)
	if err != nil {
		return textfile.TextFile{}, err
	}
	defer s.Close()
	st, err := s.stat(p)
	if err != nil {
		return textfile.TextFile{}, err
	}
	if st.isDir() {
		return textfile.TextFile{}, fmt.Errorf("%s is a folder", p)
	}
	if int64(st.Size) > textfile.MaxEditSize {
		return textfile.TextFile{}, fmt.Errorf("file is %s, too large for the built-in editor (max %s)",
			textfile.Human(int64(st.Size)), textfile.Human(textfile.MaxEditSize))
	}
	var buf bytes.Buffer
	if err := s.recv(p, &buf); err != nil {
		return textfile.TextFile{}, err
	}
	return textfile.Decode(p, buf.Bytes(), int64(st.Size), int64(st.MTime))
}

// ReadBinary loads a device file (e.g. an image) for the built-in preview tab.
func (m *Module) ReadBinary(serial, p string) (textfile.BinaryFile, error) {
	s, err := m.sync(serial)
	if err != nil {
		return textfile.BinaryFile{}, err
	}
	defer s.Close()
	st, err := s.stat(p)
	if err != nil {
		return textfile.BinaryFile{}, err
	}
	if st.isDir() {
		return textfile.BinaryFile{}, fmt.Errorf("%s is a folder", p)
	}
	if int64(st.Size) > textfile.MaxPreviewSize {
		return textfile.BinaryFile{}, fmt.Errorf("file is %s, too large to preview (max %s)",
			textfile.Human(int64(st.Size)), textfile.Human(textfile.MaxPreviewSize))
	}
	var buf bytes.Buffer
	if err := s.recv(p, &buf); err != nil {
		return textfile.BinaryFile{}, err
	}
	return textfile.EncodeBinary(p, buf.Bytes()), nil
}

// WriteText saves editor content; without force it refuses (ErrConflict) if
// the device copy changed since it was loaded.
func (m *Module) WriteText(serial string, tf textfile.TextFile, force bool) (textfile.TextFile, error) {
	s, err := m.sync(serial)
	if err != nil {
		return tf, err
	}
	defer s.Close()
	perm := fs.FileMode(0o644)
	st, err := s.stat(tf.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return tf, err
	default:
		perm = fs.FileMode(st.Mode & 0o777)
		if !force && (int64(st.Size) != tf.Size || int64(st.MTime) != tf.ModTime) {
			return tf, textfile.ErrConflict
		}
	}
	if err := s.sendFile(tf.Path, perm, uint32(time.Now().Unix()), bytes.NewReader(textfile.Encode(tf))); err != nil {
		return tf, err
	}
	if st, err = s.stat(tf.Path); err != nil {
		return tf, err
	}
	tf.Size, tf.ModTime = int64(st.Size), int64(st.MTime)
	return tf, nil
}

// ---------------- transfers ----------------

func (m *Module) Upload(serial string, localPaths []string, remoteDir string) ([]string, error) {
	ctx, err := m.live()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, lp := range localPaths {
		lp, dst := lp, path.Join(remoteDir, xfer.BaseName(lp))
		t := xfer.Transfer{SessionID: SessionID(serial), Direction: xfer.Upload, Name: xfer.BaseName(lp), Src: lp, Dst: dst, Engine: engineSync}
		ids = append(ids, m.xfers.Start(ctx, t, func(ctx context.Context, p *xfer.Progress) error {
			return m.upload(ctx, p, serial, lp, remoteDir)
		}))
	}
	return ids, nil
}

func (m *Module) Download(serial string, remotePaths []string, localDir string) ([]string, error) {
	ctx, err := m.live()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, rp := range remotePaths {
		rp := rp
		t := xfer.Transfer{SessionID: SessionID(serial), Direction: xfer.Download, Name: path.Base(rp), Src: rp, Dst: localDir, Engine: engineSync}
		ids = append(ids, m.xfers.Start(ctx, t, func(ctx context.Context, p *xfer.Progress) error {
			return m.download(ctx, p, serial, rp, localDir, false)
		}))
	}
	return ids, nil
}

// UploadPath streams a local file or folder into remoteDir on the device and
// waits until the queued transfer finishes.
func (m *Module) UploadPath(ctx context.Context, serial, localPath, remoteDir string) (xfer.Transfer, error) {
	ids, err := m.Upload(serial, []string{localPath}, remoteDir)
	if err != nil {
		return xfer.Transfer{}, err
	}
	return m.xfers.Wait(ctx, ids[0])
}

// DownloadPath streams a device file or folder into localDir and waits until
// the queued transfer finishes. When overwrite is true, an existing file or
// folder at the destination is replaced instead of auto-renamed.
func (m *Module) DownloadPath(ctx context.Context, serial, remotePath, localDir string, overwrite bool) (xfer.Transfer, error) {
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		return xfer.Transfer{}, err
	}
	liveCtx, err := m.live()
	if err != nil {
		return xfer.Transfer{}, err
	}
	t := xfer.Transfer{SessionID: SessionID(serial), Direction: xfer.Download, Name: path.Base(remotePath), Src: remotePath, Dst: localDir, Engine: engineSync}
	id := m.xfers.Start(liveCtx, t, func(tctx context.Context, p *xfer.Progress) error {
		return m.download(tctx, p, serial, remotePath, localDir, overwrite)
	})
	return m.xfers.Wait(ctx, id)
}

func (m *Module) Transfers() []xfer.Transfer { return m.xfers.List() }
func (m *Module) CancelTransfer(id string)   { m.xfers.Cancel(id) }
func (m *Module) ClearFinished()             { m.xfers.ClearFinished() }

func localPerm(fi fs.FileInfo) fs.FileMode {
	if fi.Mode().Perm()&0o111 != 0 && filepath.Separator == '/' {
		return 0o755
	}
	return 0o644
}

func (m *Module) upload(ctx context.Context, p *xfer.Progress, serial, local, remoteDir string) error {
	st, err := os.Stat(local)
	if err != nil {
		return err
	}
	dst := path.Join(remoteDir, xfer.BaseName(local))
	if !st.IsDir() {
		p.SetTotal(st.Size())
		s, err := openSync(ctx, m.addr, serial)
		if err != nil {
			return err
		}
		defer s.Close()
		return sendLocal(s, p, local, dst, st)
	}
	p.SetTotal(xfer.LocalSize(local))
	if m.tools(serial)["tar"] {
		p.SetEngine(engineTar)
		pr, pw := io.Pipe()
		var werr error
		written := make(chan struct{})
		go func() {
			werr = xfer.WriteTar(pw, local, p)
			pw.CloseWithError(werr)
			close(written)
		}()
		err := run(ctx, m.addr, serial, "tar -C "+xfer.ShQuote(remoteDir)+" -xf -", pr, nil)
		pr.Close()
		<-written
		if werr != nil && !errors.Is(werr, io.ErrClosedPipe) {
			return werr
		}
		return err
	}
	// No tar: create folders, then push files one by one over one sync connection.
	s, err := openSync(ctx, m.addr, serial)
	if err != nil {
		return err
	}
	defer s.Close()
	return filepath.WalkDir(local, func(fp string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(local, fp)
		target := path.Join(dst, filepath.ToSlash(rel))
		if d.IsDir() {
			return run(ctx, m.addr, serial, "mkdir -p "+xfer.ShQuote(target), nil, nil)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		return sendLocal(s, p, fp, target, fi)
	})
}

func sendLocal(s *syncConn, p *xfer.Progress, local, remote string, fi fs.FileInfo) error {
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	return s.sendFile(remote, localPerm(fi), uint32(fi.ModTime().Unix()), p.Reader(f))
}

func (m *Module) download(ctx context.Context, p *xfer.Progress, serial, remote, localDir string, overwrite bool) error {
	s, err := openSync(ctx, m.addr, serial)
	if err != nil {
		return err
	}
	defer s.Close()
	st, err := s.stat(remote)
	if err != nil {
		return err
	}
	isDir := st.isDir() || (st.isLink() && s.linksToDir(remote))
	name := path.Base(remote)
	dst := filepath.Join(localDir, name)
	if !overwrite {
		dst = xfer.UniquePath(dst)
	}
	p.SetDst(dst)
	if !isDir {
		p.SetTotal(int64(st.Size))
		return xfer.DownloadFile(dst, func(w io.Writer) error { return s.recv(remote, p.Writer(w)) })
	}
	if t := m.tools(serial); t["tar"] {
		p.SetEngine(engineTar)
		if t["du"] {
			var out bytes.Buffer
			if run(ctx, m.addr, serial, "du -sk "+xfer.ShQuote(remote), nil, &out) == nil {
				if f := strings.Fields(out.String()); len(f) > 0 {
					kb, _ := strconv.ParseInt(f[0], 10, 64)
					p.SetTotal(kb * 1024)
				}
			}
		}
		return m.downloadTar(ctx, p, serial, remote, localDir, dst)
	}
	if overwrite {
		_ = os.RemoveAll(dst)
	}
	return downloadWalk(ctx, p, s, remote, dst)
}

func (m *Module) downloadTar(ctx context.Context, p *xfer.Progress, serial, remote, localDir, dst string) error {
	staging, err := os.MkdirTemp(localDir, ".ternterm-*.part")
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(staging)
		}
	}()
	name := path.Base(remote)
	pr, pw := io.Pipe()
	var skipped []string
	var xerr error
	extracted := make(chan struct{})
	go func() {
		skipped, xerr = xfer.ExtractTar(ctx, p.Reader(pr), staging)
		if xerr == nil {
			io.Copy(io.Discard, p.Reader(pr)) // tar pads its output past the end marker
		}
		pr.CloseWithError(xerr)
		close(extracted)
	}()
	cmd := "tar -C " + xfer.ShQuote(path.Dir(remote)) + " -cf - " + xfer.ShQuote("./"+name)
	rerr := run(ctx, m.addr, serial, cmd, nil, pw)
	pw.CloseWithError(rerr)
	<-extracted
	if xerr != nil {
		return xerr
	}
	if rerr != nil {
		// Unreadable files make tar fail but the rest arrived: keep it, report it.
		if _, err := os.Stat(filepath.Join(staging, name)); err != nil {
			return rerr
		}
		skipped = append(skipped, "("+rerr.Error()+")")
	}
	if err := xfer.FinishTarDownload(p, staging, name, dst, skipped); err != nil {
		return err
	}
	ok = true
	return nil
}

func downloadWalk(ctx context.Context, p *xfer.Progress, s *syncConn, remote, dst string) error {
	type item struct {
		rel  string
		size uint32
	}
	var files []item
	var dirs []string
	var walk func(rel string) error
	walk = func(rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		ents, err := s.list(path.Join(remote, rel))
		if err != nil {
			return err
		}
		dirs = append(dirs, rel)
		for _, e := range ents {
			r := path.Join(rel, e.Name)
			switch {
			case e.isDir():
				if err := walk(r); err != nil {
					return err
				}
			case e.isReg():
				files = append(files, item{r, e.Size})
			}
		}
		return nil
	}
	if err := walk(""); err != nil {
		return err
	}
	var total int64
	for _, f := range files {
		total += int64(f.size)
	}
	p.SetTotal(total)
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(dst, filepath.FromSlash(d)), 0o755); err != nil {
			return err
		}
	}
	for _, f := range files {
		lp := filepath.Join(dst, filepath.FromSlash(f.rel))
		err := xfer.DownloadFile(lp, func(w io.Writer) error { return s.recv(path.Join(remote, f.rel), p.Writer(w)) })
		if err != nil {
			return err
		}
	}
	return nil
}
