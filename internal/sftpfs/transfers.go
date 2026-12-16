package sftpfs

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
	"strconv"
	"strings"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"ternterm/internal/xfer"
)

// Re-exported so callers (app.go, tests) don't need to import xfer.
type Transfer = xfer.Transfer

const EventTransfer = xfer.EventTransfer

// Engines shown in the UI.
const (
	engineSFTP = "sftp"
	engineTar  = "tar+ssh"
)

// ---------------- remote tools ----------------

// tools reports which helper commands the remote shell has. Folders go over
// one `tar` stream and folder deletes use `rm -rf` when available; anything
// else (Windows servers, restricted shells, sftp-only accounts) falls back to
// plain SFTP.
func (c *conn) tools() map[string]bool {
	c.toolsOnce.Do(func() {
		c.toolSet = map[string]bool{}
		const probe = `for t in tar rm du; do command -v $t >/dev/null 2>&1 && echo "has:$t"; done`
		var out bytes.Buffer
		if err := runRemote(context.Background(), c.ssh, probe, nil, &out); err != nil {
			return
		}
		for _, line := range strings.Fields(out.String()) {
			if t, ok := strings.CutPrefix(line, "has:"); ok {
				c.toolSet[t] = true
			}
		}
	})
	return c.toolSet
}

// runRemote runs cmd in a new SSH session with optional stdin/stdout and
// returns an error carrying stderr when the command fails.
func runRemote(ctx context.Context, sc *ssh.Client, cmd string, stdin io.Reader, stdout io.Writer) error {
	s, err := sc.NewSession()
	if err != nil {
		return err
	}
	defer s.Close()
	var stderr limitedBuffer
	s.Stdin, s.Stdout, s.Stderr = stdin, stdout, &stderr
	done := make(chan error, 1)
	go func() { done <- s.Run(cmd) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		s.Close()
		return ctx.Err()
	}
	if err != nil {
		return remoteErr(err, stderr.String())
	}
	return nil
}

func remoteErr(err error, stderr string) error {
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("%s", firstLine(msg))
	}
	return err
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// limitedBuffer keeps the first 4 KB of stderr (enough for an error message).
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := 4096 - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// remoteSize estimates a remote folder's size with `du -sk` (0 if unknown).
func remoteSize(ctx context.Context, sc *ssh.Client, p string) int64 {
	var out bytes.Buffer
	if runRemote(ctx, sc, "du -sk "+xfer.ShQuote(p), nil, &out) != nil {
		return 0
	}
	f := strings.Fields(out.String())
	if len(f) == 0 {
		return 0
	}
	kb, _ := strconv.ParseInt(f[0], 10, 64)
	return kb * 1024
}

// ---------------- upload ----------------

func (m *Module) upload(ctx context.Context, p *xfer.Progress, c *conn, local, remote string) error {
	st, err := os.Stat(local)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		p.SetTotal(st.Size())
		return uploadFile(c.sftp, p, local, remote, st.Mode())
	}
	p.SetTotal(xfer.LocalSize(local))
	if c.tools()["tar"] {
		p.SetEngine(engineTar)
		return uploadTar(ctx, p, c.ssh, local, path.Dir(remote))
	}
	return uploadWalk(ctx, p, c.sftp, local, remote)
}

// uploadTar streams the folder as a tar archive into `tar -x` on the server.
func uploadTar(ctx context.Context, p *xfer.Progress, sc *ssh.Client, local, remoteDir string) error {
	pr, pw := io.Pipe()
	var werr error
	written := make(chan struct{})
	go func() {
		werr = xfer.WriteTar(pw, local, p)
		pw.CloseWithError(werr)
		close(written)
	}()
	err := runRemote(ctx, sc, "tar -C "+xfer.ShQuote(remoteDir)+" -xf -", pr, nil)
	pr.Close() // unblocks WriteTar if the server stopped reading
	<-written
	// A local read error explains a failed remote tar better than its
	// "unexpected EOF"; ErrClosedPipe just means the remote side quit first.
	if werr != nil && !errors.Is(werr, io.ErrClosedPipe) {
		return werr
	}
	return err
}

func uploadWalk(ctx context.Context, p *xfer.Progress, c *sftp.Client, local, remote string) error {
	return filepath.WalkDir(local, func(fp string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(local, fp)
		dst := path.Join(remote, filepath.ToSlash(rel))
		if d.IsDir() {
			return c.MkdirAll(dst)
		}
		if !d.Type().IsRegular() {
			return nil // skip symlinks, devices, ...
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		return uploadFile(c, p, fp, dst, fi.Mode())
	})
}

func uploadFile(c *sftp.Client, p *xfer.Progress, local, remote string, mode fs.FileMode) error {
	lf, err := os.Open(local)
	if err != nil {
		return err
	}
	defer lf.Close()
	rf, err := c.OpenFile(remote, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("%s: %w", remote, err)
	}
	_, err = rf.ReadFromWithConcurrency(p.Reader(lf), 0)
	if cerr := rf.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// Keep the executable bit etc. (Windows reports 0666/0444 — skip that).
	if perm := mode.Perm(); perm&0o111 != 0 {
		c.Chmod(remote, perm)
	}
	return nil
}

// ---------------- download ----------------

func (m *Module) download(ctx context.Context, p *xfer.Progress, c *conn, remote, localDir string, overwrite bool) error {
	st, err := c.sftp.Stat(remote)
	if err != nil {
		return err
	}
	name := path.Base(remote)
	dst := filepath.Join(localDir, name)
	if !overwrite {
		dst = xfer.UniquePath(dst)
	}
	p.SetDst(dst)
	if !st.IsDir() {
		p.SetTotal(st.Size())
		return downloadFile(c.sftp, p, remote, dst)
	}
	if c.tools()["tar"] {
		p.SetEngine(engineTar)
		if c.tools()["du"] {
			p.SetTotal(remoteSize(ctx, c.ssh, remote))
		}
		return downloadTar(ctx, p, c.ssh, remote, localDir, dst)
	}
	if overwrite {
		_ = os.RemoveAll(dst)
	}
	return downloadWalk(ctx, p, c.sftp, remote, dst)
}

// downloadTar runs `tar -c` on the server and unpacks the stream locally into
// a hidden staging folder, which is renamed to dst only when complete.
func downloadTar(ctx context.Context, p *xfer.Progress, sc *ssh.Client, remote, localDir, dst string) error {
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

	s, err := sc.NewSession()
	if err != nil {
		return err
	}
	defer s.Close()
	var stderr limitedBuffer
	s.Stderr = &stderr
	out, err := s.StdoutPipe()
	if err != nil {
		return err
	}
	name := path.Base(remote)
	// "./name" keeps a name starting with "-" from being read as an option.
	cmd := "tar -C " + xfer.ShQuote(path.Dir(remote)) + " -cf - " + xfer.ShQuote("./"+name)
	if err := s.Start(cmd); err != nil {
		return err
	}
	skipped, err := xfer.ExtractTar(ctx, p.Reader(out), staging)
	if err != nil {
		s.Close()
		return err
	}
	io.Copy(io.Discard, p.Reader(out)) // tar pads its output past the end marker
	if err := s.Wait(); err != nil {
		// tar exits non-zero when some files were unreadable but still sends
		// the rest; keep what arrived and report the problem.
		if _, serr := os.Stat(filepath.Join(staging, name)); serr != nil {
			return remoteErr(err, stderr.String())
		}
		skipped = append(skipped, "("+firstLine(strings.TrimSpace(stderr.String()))+")")
	}
	if err := xfer.FinishTarDownload(p, staging, name, dst, skipped); err != nil {
		return err
	}
	ok = true
	return nil
}

func downloadWalk(ctx context.Context, p *xfer.Progress, c *sftp.Client, remote, dst string) error {
	var total int64
	type item struct {
		rel   string
		isDir bool
	}
	var items []item
	w := c.Walk(remote)
	for w.Step() {
		if err := w.Err(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(w.Path(), remote), "/")
		fi := w.Stat()
		if fi.IsDir() {
			items = append(items, item{rel, true})
		} else if fi.Mode().IsRegular() {
			total += fi.Size()
			items = append(items, item{rel, false})
		}
	}
	p.SetTotal(total)
	for _, it := range items {
		lp := filepath.Join(dst, filepath.FromSlash(it.rel))
		if it.isDir {
			if err := os.MkdirAll(lp, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := downloadFile(c, p, path.Join(remote, it.rel), lp); err != nil {
			return err
		}
	}
	return nil
}

func downloadFile(c *sftp.Client, p *xfer.Progress, remote, local string) error {
	rf, err := c.Open(remote)
	if err != nil {
		return fmt.Errorf("%s: %w", remote, err)
	}
	defer rf.Close()
	return xfer.DownloadFile(local, func(w io.Writer) error {
		_, err := rf.WriteTo(p.Writer(w))
		return err
	})
}
