package sftpfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"

	"freextern/internal/events"
)

type Direction string

const (
	Upload   Direction = "upload"
	Download Direction = "download"
)

// EventTransfer carries a Transfer snapshot whenever one changes.
const EventTransfer = "transfer:update"

// maxParallel is how many files transfer at once (each file already has
// many SFTP requests in flight).
const maxParallel = 3

type Transfer struct {
	ID        string    `json:"id"`
	SessionID string    `json:"sessionId"`
	Direction Direction `json:"direction"`
	Name      string    `json:"name"`
	Src       string    `json:"src"`
	Dst       string    `json:"dst"`
	Bytes     int64     `json:"bytes"`
	Total     int64     `json:"total"`
	State     string    `json:"state"` // queued | running | done | error | canceled
	Error     string    `json:"error,omitempty"`
	Engine    string    `json:"engine"` // "sftp" (rsync later)
	Started   int64     `json:"started"`
	Finished  int64     `json:"finished,omitempty"`
}

type job struct {
	mu     sync.Mutex
	t      Transfer
	bytes  atomic.Int64
	cancel context.CancelFunc
	last   time.Time
}

type transfers struct {
	emit events.Emitter
	sem  chan struct{}
	next atomic.Uint64
	mu   sync.Mutex
	jobs map[string]*job
}

func newTransfers(emit events.Emitter) *transfers {
	return &transfers{emit: emit, sem: make(chan struct{}, maxParallel), jobs: map[string]*job{}}
}

func (ts *transfers) start(ctx context.Context, sessionID string, dir Direction, src, dst string, c *sftp.Client) string {
	ctx, cancel := context.WithCancel(ctx)
	id := fmt.Sprintf("x%d", ts.next.Add(1))
	name := baseName(src)
	j := &job{cancel: cancel, t: Transfer{
		ID: id, SessionID: sessionID, Direction: dir, Name: name, Src: src, Dst: dst,
		State: "queued", Engine: "sftp", Started: time.Now().Unix(),
	}}
	ts.mu.Lock()
	ts.jobs[id] = j
	ts.mu.Unlock()
	ts.publish(j, true)

	go func() {
		select {
		case ts.sem <- struct{}{}:
			defer func() { <-ts.sem }()
		case <-ctx.Done():
			ts.finish(j, ctx.Err())
			return
		}
		ts.setState(j, "running")
		var err error
		if dir == Upload {
			err = upload(ctx, c, j, ts, src, dst)
		} else {
			err = download(ctx, c, j, ts, src, dst)
		}
		ts.finish(j, err)
	}()
	return id
}

func (ts *transfers) setState(j *job, s string) {
	j.mu.Lock()
	j.t.State = s
	j.mu.Unlock()
	ts.publish(j, true)
}

func (ts *transfers) setTotal(j *job, n int64) {
	j.mu.Lock()
	j.t.Total = n
	j.mu.Unlock()
	ts.publish(j, true)
}

func (ts *transfers) setDst(j *job, dst string) {
	j.mu.Lock()
	j.t.Dst = dst
	j.mu.Unlock()
}

func (ts *transfers) finish(j *job, err error) {
	j.mu.Lock()
	switch {
	case err == nil:
		j.t.State = "done"
	case errors.Is(err, context.Canceled):
		j.t.State = "canceled"
	default:
		j.t.State = "error"
		j.t.Error = err.Error()
	}
	j.t.Finished = time.Now().Unix()
	j.mu.Unlock()
	j.cancel()
	ts.publish(j, true)
}

// publish emits a snapshot; progress-only updates are throttled.
func (ts *transfers) publish(j *job, force bool) {
	j.mu.Lock()
	if !force && time.Since(j.last) < 150*time.Millisecond {
		j.mu.Unlock()
		return
	}
	j.last = time.Now()
	j.t.Bytes = j.bytes.Load()
	snap := j.t
	j.mu.Unlock()
	ts.emit.Emit(EventTransfer, snap)
}

func (ts *transfers) cancel(id string) {
	ts.mu.Lock()
	j := ts.jobs[id]
	ts.mu.Unlock()
	if j != nil {
		j.cancel()
	}
}

func (ts *transfers) cancelAll() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for _, j := range ts.jobs {
		j.cancel()
	}
}

func (ts *transfers) list() []Transfer {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	out := make([]Transfer, 0, len(ts.jobs))
	for _, j := range ts.jobs {
		j.mu.Lock()
		t := j.t
		j.mu.Unlock()
		t.Bytes = j.bytes.Load()
		out = append(out, t)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

func (ts *transfers) clearFinished() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for id, j := range ts.jobs {
		j.mu.Lock()
		s := j.t.State
		j.mu.Unlock()
		if s == "done" || s == "error" || s == "canceled" {
			delete(ts.jobs, id)
		}
	}
}

// counter adds transferred bytes to the job and stops on cancel.
type counter struct {
	ctx context.Context
	j   *job
	ts  *transfers
}

func (c counter) add(n int) error {
	c.j.bytes.Add(int64(n))
	c.ts.publish(c.j, false)
	return c.ctx.Err()
}

type countingReader struct {
	r io.Reader
	c counter
}

func (r countingReader) Read(p []byte) (int, error) {
	if err := r.c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(p)
	if cerr := r.c.add(n); cerr != nil && err == nil {
		err = cerr
	}
	return n, err
}

type countingWriter struct {
	w io.Writer
	c counter
}

func (w countingWriter) Write(p []byte) (int, error) {
	if err := w.c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.w.Write(p)
	if cerr := w.c.add(n); cerr != nil && err == nil {
		err = cerr
	}
	return n, err
}

// ---------------- upload ----------------

func upload(ctx context.Context, c *sftp.Client, j *job, ts *transfers, local, remote string) error {
	st, err := os.Stat(local)
	if err != nil {
		return err
	}
	cnt := counter{ctx: ctx, j: j, ts: ts}
	if !st.IsDir() {
		ts.setTotal(j, st.Size())
		return uploadFile(c, cnt, local, remote, st.Mode())
	}
	// Folder: size everything first so the progress bar is meaningful.
	var total int64
	filepath.WalkDir(local, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	ts.setTotal(j, total)
	return filepath.WalkDir(local, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(local, p)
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
		return uploadFile(c, cnt, p, dst, fi.Mode())
	})
}

func uploadFile(c *sftp.Client, cnt counter, local, remote string, mode fs.FileMode) error {
	lf, err := os.Open(local)
	if err != nil {
		return err
	}
	defer lf.Close()
	rf, err := c.OpenFile(remote, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("%s: %w", remote, err)
	}
	_, err = rf.ReadFromWithConcurrency(countingReader{r: lf, c: cnt}, 0)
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

func download(ctx context.Context, c *sftp.Client, j *job, ts *transfers, remote, localDir string) error {
	st, err := c.Stat(remote)
	if err != nil {
		return err
	}
	dst := uniquePath(filepath.Join(localDir, path.Base(remote)))
	ts.setDst(j, dst)
	cnt := counter{ctx: ctx, j: j, ts: ts}
	if !st.IsDir() {
		ts.setTotal(j, st.Size())
		return downloadFile(c, cnt, remote, dst)
	}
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
	ts.setTotal(j, total)
	for _, it := range items {
		lp := filepath.Join(dst, filepath.FromSlash(it.rel))
		if it.isDir {
			if err := os.MkdirAll(lp, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := downloadFile(c, cnt, path.Join(remote, it.rel), lp); err != nil {
			return err
		}
	}
	return nil
}

// downloadFile writes to "<name>.part" and renames on success, so a failed or
// canceled download never leaves a truncated file under the real name.
func downloadFile(c *sftp.Client, cnt counter, remote, local string) error {
	rf, err := c.Open(remote)
	if err != nil {
		return fmt.Errorf("%s: %w", remote, err)
	}
	defer rf.Close()
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return err
	}
	part := local + ".part"
	lf, err := os.Create(part)
	if err != nil {
		return err
	}
	_, err = rf.WriteTo(countingWriter{w: lf, c: cnt})
	if cerr := lf.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(part)
		return err
	}
	return os.Rename(part, local)
}

// uniquePath returns p, or "name (1).ext", "name (2).ext"... if p exists.
func uniquePath(p string) string {
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 1; ; i++ {
		q := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Lstat(q); errors.Is(err, fs.ErrNotExist) {
			return q
		}
	}
}
