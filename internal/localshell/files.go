package localshell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"ternterm/internal/osutil"
	"ternterm/internal/textfile"
	"ternterm/internal/xfer"
)

const engineLocal = "local"

// Entry has the same JSON shape as sftpfs.Entry and adb.Entry so the UI shares one panel.
type Entry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime int64  `json:"modTime"`
	IsDir   bool   `json:"isDir"`
	IsLink  bool   `json:"isLink"`
}

// SessionID is how local file panels and their transfers are tagged.
func SessionID(termID string) string { return "local:" + termID }

func (m *Module) live() (context.Context, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.on || m.ctx == nil {
		return nil, errors.New("Local Shell module is disabled")
	}
	return m.ctx, nil
}

// Home returns the user's home directory on this machine.
func (m *Module) Home() (string, error) {
	if _, err := m.live(); err != nil {
		return "", err
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home, nil
	}
	if runtime.GOOS == "windows" {
		return `C:\`, nil
	}
	return "/", nil
}

// Hostname returns this machine's hostname so the UI can verify OSC 7 folder reports.
func (m *Module) Hostname() (string, error) {
	if _, err := m.live(); err != nil {
		return "", err
	}
	return os.Hostname()
}

// List reads a local directory. On Windows, "" or "/" lists available drive letters.
func (m *Module) List(dir string) ([]Entry, error) {
	if _, err := m.live(); err != nil {
		return nil, err
	}
	dir = strings.TrimSpace(dir)
	if runtime.GOOS == "windows" {
		if dir == "" || dir == "/" || dir == `\` {
			return listRootEntries()
		}
		// Bare drive letter like "C:" means C's working directory in Windows;
		// normalize to "C:\" so the user always sees the drive root.
		if len(dir) == 2 && dir[1] == ':' {
			dir += `\`
		}
	} else if dir == "" {
		dir = "/"
	}
	dir = filepath.Clean(dir)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(ents))
	for _, d := range ents {
		full := filepath.Join(dir, d.Name())
		isLink := d.Type()&fs.ModeSymlink != 0
		info, err := d.Info()
		if err != nil {
			continue
		}
		e := Entry{
			Name:    d.Name(),
			Path:    full,
			Size:    info.Size(),
			Mode:    info.Mode().String(),
			ModTime: info.ModTime().Unix(),
			IsDir:   d.IsDir(),
			IsLink:  isLink,
		}
		if isLink {
			if target, err := os.Stat(full); err == nil {
				e.IsDir = target.IsDir()
				e.Size = target.Size()
				e.ModTime = target.ModTime().Unix()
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

func (m *Module) Mkdir(p string) error {
	if _, err := m.live(); err != nil {
		return err
	}
	return os.Mkdir(p, 0o755)
}

func (m *Module) Rename(from, to string) error {
	if _, err := m.live(); err != nil {
		return err
	}
	return os.Rename(from, to)
}

// Remove deletes a local file or folder recursively, refusing filesystem roots.
func (m *Module) Remove(p string) error {
	if _, err := m.live(); err != nil {
		return err
	}
	p = strings.TrimSpace(p)
	if p == "" {
		return fmt.Errorf("refusing to delete %q", p)
	}
	clean := filepath.Clean(p)
	if !filepath.IsAbs(clean) || filepath.Dir(clean) == clean {
		return fmt.Errorf("refusing to delete %q", p)
	}
	return os.RemoveAll(clean)
}

// OpenExternal opens a local file with its OS-associated application.
func (m *Module) OpenExternal(p string) error {
	if _, err := m.live(); err != nil {
		return err
	}
	return osutil.OpenDefault(p)
}

// ---------------- built-in editor ----------------

// ReadText loads a local text file for the built-in editor.
func (m *Module) ReadText(p string) (textfile.TextFile, error) {
	if _, err := m.live(); err != nil {
		return textfile.TextFile{}, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return textfile.TextFile{}, err
	}
	if st.IsDir() {
		return textfile.TextFile{}, fmt.Errorf("%s is a folder", p)
	}
	if st.Size() > textfile.MaxEditSize {
		return textfile.TextFile{}, fmt.Errorf("file is %s, too large for the built-in editor (max %s)",
			textfile.Human(st.Size()), textfile.Human(textfile.MaxEditSize))
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return textfile.TextFile{}, err
	}
	return textfile.Decode(p, b, st.Size(), st.ModTime().Unix())
}

// ReadBinary loads a local file (e.g. an image) for the built-in preview tab.
func (m *Module) ReadBinary(p string) (textfile.BinaryFile, error) {
	if _, err := m.live(); err != nil {
		return textfile.BinaryFile{}, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return textfile.BinaryFile{}, err
	}
	if st.IsDir() {
		return textfile.BinaryFile{}, fmt.Errorf("%s is a folder", p)
	}
	if st.Size() > textfile.MaxPreviewSize {
		return textfile.BinaryFile{}, fmt.Errorf("file is %s, too large to preview (max %s)",
			textfile.Human(st.Size()), textfile.Human(textfile.MaxPreviewSize))
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return textfile.BinaryFile{}, err
	}
	return textfile.EncodeBinary(p, b), nil
}

// WriteText saves editor content to a local file; without force it refuses
// (ErrConflict) if the file changed on disk since it was loaded.
func (m *Module) WriteText(tf textfile.TextFile, force bool) (textfile.TextFile, error) {
	if _, err := m.live(); err != nil {
		return tf, err
	}
	if !force {
		st, err := os.Stat(tf.Path)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return tf, err
		case st.Size() != tf.Size || st.ModTime().Unix() != tf.ModTime:
			return tf, textfile.ErrConflict
		}
	}
	data := textfile.Encode(tf)
	f, err := os.OpenFile(tf.Path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return tf, err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return tf, err
	}
	if err := f.Close(); err != nil {
		return tf, err
	}
	st, err := os.Stat(tf.Path)
	if err != nil {
		return tf, err
	}
	tf.Size, tf.ModTime = st.Size(), st.ModTime().Unix()
	return tf, nil
}

// ---------------- local copy transfers ----------------

// CopyIn copies local files/folders into dstDir (used by drag-and-drop and Upload button).
func (m *Module) CopyIn(sessionID string, srcPaths []string, dstDir string) ([]string, error) {
	return m.copyItems(sessionID, xfer.Upload, srcPaths, dstDir)
}

// CopyOut copies selected files/folders to dstDir (used by Download / Copy-to button).
func (m *Module) CopyOut(sessionID string, srcPaths []string, dstDir string) ([]string, error) {
	return m.copyItems(sessionID, xfer.Download, srcPaths, dstDir)
}

// UploadPath copies a local file or folder into dstDir and waits until the
// queued transfer finishes.
func (m *Module) UploadPath(ctx context.Context, srcPath, dstDir string) (xfer.Transfer, error) {
	ids, err := m.CopyIn("local", []string{srcPath}, dstDir)
	if err != nil {
		return xfer.Transfer{}, err
	}
	return m.xfers.Wait(ctx, ids[0])
}

// DownloadPath copies a local file or folder into dstDir and waits until the
// queued transfer finishes. When overwrite is true, an existing file or folder
// at the destination is replaced instead of auto-renamed.
func (m *Module) DownloadPath(ctx context.Context, srcPath, dstDir string, overwrite bool) (xfer.Transfer, error) {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return xfer.Transfer{}, err
	}
	ids, err := m.copyItemsOpts("local", xfer.Download, []string{srcPath}, dstDir, overwrite)
	if err != nil {
		return xfer.Transfer{}, err
	}
	return m.xfers.Wait(ctx, ids[0])
}

func (m *Module) copyItems(sessionID string, dir xfer.Direction, srcPaths []string, dstDir string) ([]string, error) {
	return m.copyItemsOpts(sessionID, dir, srcPaths, dstDir, false)
}

func (m *Module) copyItemsOpts(sessionID string, dir xfer.Direction, srcPaths []string, dstDir string, overwrite bool) ([]string, error) {
	ctx, err := m.live()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(dstDir) == "" {
		return nil, errors.New("destination folder is empty")
	}
	var ids []string
	for _, src := range srcPaths {
		src := src
		dst := filepath.Join(dstDir, xfer.BaseName(src))
		if !overwrite {
			dst = xfer.UniquePath(dst)
		}
		t := xfer.Transfer{
			SessionID: sessionID,
			Direction: dir,
			Name:      xfer.BaseName(src),
			Src:       src,
			Dst:       dst,
			Engine:    engineLocal,
		}
		ids = append(ids, m.xfers.Start(ctx, t, func(ctx context.Context, p *xfer.Progress) error {
			if overwrite {
				if fi, err := os.Lstat(dst); err == nil && fi.IsDir() {
					_ = os.RemoveAll(dst)
				}
			}
			return copyPath(ctx, p, src, dst)
		}))
	}
	return ids, nil
}

func copyPath(ctx context.Context, p *xfer.Progress, src, dst string) error {
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	absDst, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	st, err := os.Stat(absSrc)
	if err != nil {
		return err
	}
	if st.IsDir() {
		if rel, err := filepath.Rel(absSrc, absDst); err == nil && (rel == "." || !strings.HasPrefix(rel, "..")) {
			return errors.New("cannot copy a folder into itself")
		}
		p.SetTotal(xfer.LocalSize(absSrc))
		var skipped int
		err := filepath.WalkDir(absSrc, func(cur string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			rel, err := filepath.Rel(absSrc, cur)
			if err != nil {
				return err
			}
			target := filepath.Join(absDst, rel)
			if d.Type()&fs.ModeSymlink != 0 {
				skipped++
				return nil
			}
			if d.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			if !d.Type().IsRegular() {
				return nil
			}
			return copyRegularFile(p, cur, target)
		})
		if skipped > 0 {
			p.SetNote(fmt.Sprintf("skipped %d symlink(s)", skipped))
		}
		return err
	}
	p.SetTotal(st.Size())
	return copyRegularFile(p, absSrc, absDst)
}

func copyRegularFile(p *xfer.Progress, src, dst string) error {
	r, err := os.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	return xfer.DownloadFile(dst, func(w io.Writer) error {
		_, err := io.Copy(p.Writer(w), r)
		return err
	})
}

func (m *Module) Transfers() []xfer.Transfer { return m.xfers.List() }
func (m *Module) CancelTransfer(id string)   { m.xfers.Cancel(id) }
func (m *Module) ClearFinished()             { m.xfers.ClearFinished() }
