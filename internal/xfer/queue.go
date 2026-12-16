// Package xfer is the transfer queue shared by every file panel (SFTP, ADB):
// it runs jobs a few at a time, tracks progress and publishes snapshots to
// the UI as "transfer:update" events. What a job actually does (SFTP copy,
// tar over SSH, ADB sync, ...) is a function supplied by the caller.
package xfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ternterm/internal/events"
)

// EventTransfer carries a Transfer snapshot whenever one changes.
const EventTransfer = "transfer:update"

type Direction string

const (
	Upload   Direction = "upload"
	Download Direction = "download"
)

type Transfer struct {
	ID        string    `json:"id"`
	SessionID string    `json:"sessionId"` // terminal session ID, or "adb:<serial>"
	Direction Direction `json:"direction"`
	Name      string    `json:"name"`
	Src       string    `json:"src"`
	Dst       string    `json:"dst"`
	Bytes     int64     `json:"bytes"`
	Total     int64     `json:"total"` // 0 = unknown
	State     string    `json:"state"` // queued | running | done | error | canceled
	Error     string    `json:"error,omitempty"`
	Note      string    `json:"note,omitempty"` // non-fatal remarks, e.g. skipped symlinks
	Engine    string    `json:"engine"`         // sftp | tar+ssh | adb-sync | tar+adb
	Started   int64     `json:"started"`
	Finished  int64     `json:"finished,omitempty"`
}

// RunFunc does the work of one transfer, reporting through p.
type RunFunc func(ctx context.Context, p *Progress) error

type job struct {
	mu     sync.Mutex
	t      Transfer
	bytes  atomic.Int64
	cancel context.CancelFunc
	last   time.Time
	done   chan struct{}
}

type Queue struct {
	prefix string
	emit   events.Emitter
	sem    chan struct{}
	next   atomic.Uint64
	mu     sync.Mutex
	jobs   map[string]*job
}

// NewQueue makes a queue whose IDs start with prefix (keep prefixes unique
// across queues: the UI tells transfers apart by ID). parallel is how many
// jobs run at once.
func NewQueue(prefix string, emit events.Emitter, parallel int) *Queue {
	if parallel < 1 {
		parallel = 1
	}
	return &Queue{prefix: prefix, emit: emit, sem: make(chan struct{}, parallel), jobs: map[string]*job{}}
}

// Start queues a job and returns its ID at once; run executes later in its
// own goroutine. t provides SessionID/Direction/Name/Src/Dst/Engine.
func (q *Queue) Start(ctx context.Context, t Transfer, run RunFunc) string {
	ctx, cancel := context.WithCancel(ctx)
	t.ID = fmt.Sprintf("%s%d", q.prefix, q.next.Add(1))
	t.State = "queued"
	t.Started = time.Now().Unix()
	j := &job{cancel: cancel, t: t, done: make(chan struct{})}
	q.mu.Lock()
	q.jobs[t.ID] = j
	q.mu.Unlock()
	q.publish(j, true)

	go func() {
		select {
		case q.sem <- struct{}{}:
			defer func() { <-q.sem }()
		case <-ctx.Done():
			q.finish(j, ctx.Err())
			return
		}
		q.update(j, func(t *Transfer) { t.State = "running" })
		q.finish(j, run(ctx, &Progress{ctx: ctx, q: q, j: j}))
	}()
	return t.ID
}

func (q *Queue) update(j *job, f func(*Transfer)) {
	j.mu.Lock()
	f(&j.t)
	j.mu.Unlock()
	q.publish(j, true)
}

func (q *Queue) finish(j *job, err error) {
	q.update(j, func(t *Transfer) {
		switch {
		case err == nil:
			t.State = "done"
		case errors.Is(err, context.Canceled):
			t.State = "canceled"
		default:
			t.State = "error"
			t.Error = err.Error()
		}
		t.Finished = time.Now().Unix()
	})
	j.cancel()
	close(j.done)
}

// Wait blocks until transfer id finishes or ctx is canceled. If ctx is
// canceled first, Wait requests cancellation of the transfer.
func (q *Queue) Wait(ctx context.Context, id string) (Transfer, error) {
	q.mu.Lock()
	j, ok := q.jobs[id]
	q.mu.Unlock()
	if !ok {
		return Transfer{}, fmt.Errorf("transfer %s not found", id)
	}
	select {
	case <-j.done:
	case <-ctx.Done():
		q.Cancel(id)
		return Transfer{}, ctx.Err()
	}
	j.mu.Lock()
	t := j.t
	j.mu.Unlock()
	switch t.State {
	case "error":
		return t, errors.New(t.Error)
	case "canceled":
		return t, context.Canceled
	default:
		return t, nil
	}
}

// publish emits a snapshot; progress-only updates are throttled to one per 150ms.
func (q *Queue) publish(j *job, force bool) {
	j.mu.Lock()
	if !force && time.Since(j.last) < 150*time.Millisecond {
		j.mu.Unlock()
		return
	}
	j.last = time.Now()
	j.t.Bytes = j.bytes.Load()
	snap := j.t
	j.mu.Unlock()
	q.emit.Emit(EventTransfer, snap)
}

func (q *Queue) Cancel(id string) {
	q.mu.Lock()
	j := q.jobs[id]
	q.mu.Unlock()
	if j != nil {
		j.cancel()
	}
}

func (q *Queue) CancelAll() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		j.cancel()
	}
}

func (q *Queue) List() []Transfer {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Transfer, 0, len(q.jobs))
	for _, j := range q.jobs {
		j.mu.Lock()
		t := j.t
		j.mu.Unlock()
		t.Bytes = j.bytes.Load()
		out = append(out, t)
	}
	sort.Slice(out, func(a, b int) bool {
		return out[a].Started < out[b].Started || (out[a].Started == out[b].Started && out[a].ID < out[b].ID)
	})
	return out
}

func (q *Queue) ClearFinished() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, j := range q.jobs {
		j.mu.Lock()
		s := j.t.State
		j.mu.Unlock()
		if s == "done" || s == "error" || s == "canceled" {
			delete(q.jobs, id)
		}
	}
}

// Progress is how a running job reports back.
type Progress struct {
	ctx context.Context
	q   *Queue
	j   *job
}

func (p *Progress) Ctx() context.Context { return p.ctx }
func (p *Progress) SetTotal(n int64)   { p.q.update(p.j, func(t *Transfer) { t.Total = n }) }
func (p *Progress) SyncTotal()         { p.q.update(p.j, func(t *Transfer) { t.Total = p.j.bytes.Load() }) }
func (p *Progress) SetDst(s string)    { p.q.update(p.j, func(t *Transfer) { t.Dst = s }) }
func (p *Progress) SetEngine(s string)   { p.q.update(p.j, func(t *Transfer) { t.Engine = s }) }
func (p *Progress) SetNote(s string)     { p.q.update(p.j, func(t *Transfer) { t.Note = s }) }

// Add counts n transferred bytes; it returns the context error once canceled.
func (p *Progress) Add(n int) error {
	p.j.bytes.Add(int64(n))
	p.q.publish(p.j, false)
	return p.ctx.Err()
}

// Reader counts everything read through it and stops on cancel.
func (p *Progress) Reader(r io.Reader) io.Reader { return countingReader{r, p} }

// Writer counts everything written through it and stops on cancel.
func (p *Progress) Writer(w io.Writer) io.Writer { return countingWriter{w, p} }

type countingReader struct {
	r io.Reader
	p *Progress
}

func (r countingReader) Read(b []byte) (int, error) {
	if err := r.p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(b)
	if cerr := r.p.Add(n); cerr != nil && err == nil {
		err = cerr
	}
	return n, err
}

type countingWriter struct {
	w io.Writer
	p *Progress
}

func (w countingWriter) Write(b []byte) (int, error) {
	if err := w.p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.w.Write(b)
	if cerr := w.p.Add(n); cerr != nil && err == nil {
		err = cerr
	}
	return n, err
}

// UniquePath returns p, or "name (1).ext", "name (2).ext"... if p exists.
func UniquePath(p string) string {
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

// BaseName works for both Windows and POSIX paths.
func BaseName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// LocalSize is the total size of the regular files under p (p itself if a file).
func LocalSize(p string) int64 {
	var total int64
	filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// DownloadFile copies r to local via "<local>.part" and a rename, so a failed
// or canceled download never leaves a truncated file under the real name.
func DownloadFile(local string, copyTo func(w io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return err
	}
	part := local + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	err = copyTo(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(part)
		return err
	}
	return os.Rename(part, local)
}
