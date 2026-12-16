package xfer

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// Folders are moved as one tar stream when the remote side has `tar`: a
// single request instead of one round trip per file and directory, which is
// what makes folders of many small files slow over SFTP or ADB sync.

// ShQuote quotes s for a POSIX shell ('...' with embedded ' escaped).
func ShQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ExtractTar unpacks a tar stream into dir. Only directories, regular files
// and hard links are created; anything else (symlinks, devices) and names
// that cannot exist safely on this OS are skipped and returned in skipped.
// Entry names can never escape dir.
func ExtractTar(ctx context.Context, r io.Reader, dir string) (skipped []string, err error) {
	tr := tar.NewReader(r)
	for {
		if err := ctx.Err(); err != nil {
			return skipped, err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return skipped, nil
		}
		if err != nil {
			return skipped, err
		}
		target, ok := safeJoin(dir, h.Name)
		if !ok {
			skipped = append(skipped, h.Name)
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return skipped, err
			}
		case tar.TypeReg:
			if err := writeEntry(target, tr, h); err != nil {
				return skipped, err
			}
		case tar.TypeLink:
			// A hard link to a file earlier in the archive: copy it.
			src, ok := safeJoin(dir, h.Linkname)
			f, err := os.Open(src)
			if !ok || err != nil {
				skipped = append(skipped, h.Name)
				continue
			}
			err = writeEntry(target, f, h)
			f.Close()
			if err != nil {
				return skipped, err
			}
		default:
			skipped = append(skipped, h.Name)
		}
	}
}

func writeEntry(target string, r io.Reader, h *tar.Header) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		os.Chmod(target, fs.FileMode(h.Mode)&0o777|0o600)
	}
	if !h.ModTime.IsZero() {
		os.Chtimes(target, h.ModTime, h.ModTime)
	}
	return nil
}

// safeJoin maps a tar entry name to a path inside dir, or reports false when
// the name would land outside dir or cannot be represented on this OS.
func safeJoin(dir, name string) (string, bool) {
	name = strings.TrimPrefix(path.Clean("/"+name), "/")
	if name == "" || name == "." {
		return "", false
	}
	if runtime.GOOS == "windows" && strings.ContainsAny(name, `\:*?"<>|`) {
		return "", false
	}
	p := filepath.Join(dir, filepath.FromSlash(name))
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return p, true
}

// WriteTar writes the local file or folder root into w as a tar stream whose
// entries start with root's base name. File contents are counted on p.
func WriteTar(w io.Writer, root string, p *Progress) error {
	tw := tar.NewWriter(w)
	base := BaseName(root)
	err := filepath.WalkDir(root, func(fp string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := p.Ctx().Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, fp)
		name := path.Join(base, filepath.ToSlash(rel))
		fi, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: 0o755, ModTime: fi.ModTime()})
		case d.Type().IsRegular():
			mode := int64(0o644)
			if fi.Mode().Perm()&0o111 != 0 && runtime.GOOS != "windows" {
				mode = 0o755
			}
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: fi.Size(), ModTime: fi.ModTime()}); err != nil {
				return err
			}
			f, err := os.Open(fp)
			if err != nil {
				return err
			}
			defer f.Close()
			n, err := io.Copy(tw, p.Reader(f))
			if err == nil && n != fi.Size() {
				err = fmt.Errorf("%s changed size while uploading", fp)
			}
			return err
		default:
			return nil // symlinks, devices: skipped
		}
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

// FinishTarDownload moves the extracted top folder out of the staging dir to
// dst (safely replacing an existing dst when overwrite was requested), syncs
// Total to the actual tar bytes transferred, and turns skipped entries into a
// note for the UI.
func FinishTarDownload(p *Progress, staging, name, dst string, skipped []string) error {
	src := filepath.Join(staging, name)
	var backup string
	if _, err := os.Lstat(dst); err == nil {
		backup = dst + ".ternterm-old"
		_ = os.RemoveAll(backup)
		if err := os.Rename(dst, backup); err != nil {
			return err
		}
	}
	if err := os.Rename(src, dst); err != nil {
		if backup != "" {
			_ = os.Rename(backup, dst)
		}
		return err
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	os.RemoveAll(staging)
	if p != nil {
		p.SyncTotal()
		if len(skipped) > 0 {
			p.SetNote(fmt.Sprintf("skipped %d item(s) that cannot be stored here (symlinks, devices or invalid names), e.g. %s", len(skipped), skipped[0]))
		}
	}
	return nil
}
