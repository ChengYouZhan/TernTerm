package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

const (
	defaultJobBufferBytes = 1024 * 1024      // 1 MiB retained per stream
	maxJobBufferBytes     = 16 * 1024 * 1024 // 16 MiB cap per stream
	maxFinishedJobs       = 64
)

// jobBuffer is a thread-safe sliding-window byte buffer that tracks total
// bytes written so callers can read incrementally by byte offset.
type jobBuffer struct {
	mu      sync.Mutex
	data    []byte
	max     int
	base    int64 // byte offset of data[0]
	total   int64 // total bytes ever written
	updated chan struct{}
}

func newJobBuffer(maxBytes int) *jobBuffer {
	if maxBytes <= 0 {
		maxBytes = defaultJobBufferBytes
	}
	if maxBytes > maxJobBufferBytes {
		maxBytes = maxJobBufferBytes
	}
	return &jobBuffer{
		max:     maxBytes,
		updated: make(chan struct{}),
	}
}

func (b *jobBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b.mu.Lock()
	b.data = append(b.data, p...)
	b.total += int64(len(p))
	if len(b.data) > b.max {
		drop := len(b.data) - b.max
		// Copy into a fresh slice when the discarded prefix gets large so the
		// backing array does not grow unboundedly.
		if cap(b.data) > b.max*2 {
			next := make([]byte, b.max)
			copy(next, b.data[drop:])
			b.data = next
		} else {
			b.data = b.data[drop:]
		}
		b.base += int64(drop)
	}
	close(b.updated)
	b.updated = make(chan struct{})
	b.mu.Unlock()
	return len(p), nil
}

// trimIncompleteTail backs off the end of avail so incremental reads never
// split a multi-byte UTF-8 rune or an ANSI escape sequence across chunks.
func trimIncompleteTail(avail []byte) []byte {
	// 1. Back off an incomplete trailing UTF-8 rune (at most 3 trailing bytes).
	for i := len(avail) - 1; i >= 0 && len(avail)-i <= 4; i-- {
		if utf8.RuneStart(avail[i]) {
			if !utf8.FullRune(avail[i:]) {
				avail = avail[:i]
			}
			break
		}
	}
	// 2. Back off an incomplete trailing ANSI escape sequence (look back <= 64 bytes).
	limit := len(avail) - 64
	if limit < 0 {
		limit = 0
	}
	for esc := len(avail) - 1; esc >= limit; esc-- {
		if avail[esc] != 0x1b {
			continue
		}
		tail := avail[esc:]
		if isIncompleteANSI(tail) {
			avail = avail[:esc]
		}
		break
	}
	return avail
}

func isIncompleteANSI(seq []byte) bool {
	if len(seq) == 0 || seq[0] != 0x1b {
		return false
	}
	if len(seq) == 1 {
		return true
	}
	switch seq[1] {
	case '[': // CSI: ESC [ params... final(0x40..0x7E)
		for i := 2; i < len(seq); i++ {
			if seq[i] >= 0x40 && seq[i] <= 0x7e {
				return false
			}
		}
		return true
	case ']': // OSC: ESC ] ... (BEL or ST)
		for i := 2; i < len(seq); i++ {
			if seq[i] == 0x07 {
				return false
			}
			if seq[i] == 0x1b && i+1 < len(seq) && seq[i+1] == '\\' {
				return false
			}
		}
		return true
	case '(', ')', '*', '+': // 3-byte charset designation
		return len(seq) < 3
	default:
		return false
	}
}

// readFrom returns up to maxBytes starting at offset, the next offset to pass
// on a subsequent call, the total bytes written so far, whether any bytes
// between offset and base were evicted, and a channel closed on the next write.
// When done is false or more buffered bytes follow maxBytes, incomplete UTF-8
// runes and ANSI escape sequences at the end of the chunk are held back for
// the next read.
func (b *jobBuffer) readFrom(offset int64, maxBytes int, done bool) (chunk string, nextOffset int64, total int64, dropped bool, waitCh <-chan struct{}) {
	if offset < 0 {
		offset = 0
	}
	if maxBytes <= 0 {
		maxBytes = 65536
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	total = b.total
	waitCh = b.updated
	start := offset
	if start < b.base {
		start = b.base
		dropped = true
	}
	if start >= b.total {
		return "", b.total, b.total, dropped, waitCh
	}
	rel := int(start - b.base)
	rem := b.data[rel:]
	capped := len(rem) > maxBytes
	avail := rem
	if capped {
		avail = rem[:maxBytes]
	}
	if !done || capped {
		trimmed := trimIncompleteTail(avail)
		// Avoid stalling if a malformed sequence is longer than maxBytes.
		if len(trimmed) > 0 || !capped || maxBytes < 64 {
			avail = trimmed
		}
	}
	nextOffset = start + int64(len(avail))
	return string(avail), nextOffset, total, dropped, waitCh
}

func (b *jobBuffer) totalBytes() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}

func (b *jobBuffer) readAll() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data), b.base > 0
}

type execJob struct {
	id        string
	target    string
	command   string
	startedAt time.Time
	stdout    *jobBuffer
	stderr    *jobBuffer
	cancel    context.CancelFunc
	doneCh    chan struct{}

	mu              sync.Mutex
	kind            string // "background" | "sync" | "detached"
	status          string // "running" | "done" | "failed" | "killed" | "timed_out"
	exitCode        int
	errMsg          string
	finishedAt      time.Time
	killed          bool
	deliveredStdout int64
	deliveredStderr int64
}

func (j *execJob) deliveredOffsets() (int64, int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.deliveredStdout, j.deliveredStderr
}

func (j *execJob) advanceDelivered(nextOut, nextErr int64) {
	j.mu.Lock()
	if nextOut > j.deliveredStdout {
		j.deliveredStdout = nextOut
	}
	if nextErr > j.deliveredStderr {
		j.deliveredStderr = nextErr
	}
	j.mu.Unlock()
}

func (j *execJob) finish(exitCode int, timedOut bool, runErr error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status != "running" {
		return
	}
	j.finishedAt = time.Now()
	j.exitCode = exitCode
	switch {
	case j.killed:
		j.status = "killed"
		j.exitCode = -1
	case timedOut:
		j.status = "timed_out"
		j.exitCode = -1
	case runErr != nil:
		j.status = "failed"
		j.exitCode = -1
		j.errMsg = runErr.Error()
	default:
		j.status = "done"
	}
	close(j.doneCh)
}

func (j *execJob) kill() {
	j.mu.Lock()
	if j.status == "running" {
		j.killed = true
	}
	cancel := j.cancel
	j.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (j *execJob) durationMs() int64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.finishedAt.IsZero() {
		return j.finishedAt.Sub(j.startedAt).Milliseconds()
	}
	return time.Since(j.startedAt).Milliseconds()
}

func (j *execJob) summary() map[string]any {
	j.mu.Lock()
	status := j.status
	exitCode := j.exitCode
	errMsg := j.errMsg
	dur := j.finishedAt.Sub(j.startedAt).Milliseconds()
	if j.finishedAt.IsZero() {
		dur = time.Since(j.startedAt).Milliseconds()
	}
	j.mu.Unlock()

	m := map[string]any{
		"jobId":            j.id,
		"target":           j.target,
		"command":          j.command,
		"status":           status,
		"done":             status != "running",
		"durationMs":       dur,
		"stdoutTotalBytes": j.stdout.totalBytes(),
		"stderrTotalBytes": j.stderr.totalBytes(),
	}
	if status != "running" {
		m["exitCode"] = exitCode
	}
	if errMsg != "" {
		m["error"] = errMsg
	}
	return m
}

func (j *execJob) snapshot(stdoutOffset, stderrOffset int64, maxBytes int) map[string]any {
	j.mu.Lock()
	status := j.status
	exitCode := j.exitCode
	errMsg := j.errMsg
	dur := j.finishedAt.Sub(j.startedAt).Milliseconds()
	if j.finishedAt.IsZero() {
		dur = time.Since(j.startedAt).Milliseconds()
	}
	j.mu.Unlock()

	done := status != "running"
	outStr, nextOut, totalOut, outDropped, _ := j.stdout.readFrom(stdoutOffset, maxBytes, done)
	errStr, nextErr, totalErr, errDropped, _ := j.stderr.readFrom(stderrOffset, maxBytes, done)

	res := map[string]any{
		"jobId":            j.id,
		"target":           j.target,
		"command":          j.command,
		"status":           status,
		"done":             status != "running",
		"durationMs":       dur,
		"stdout":           outStr,
		"stderr":           errStr,
		"stdoutOffset":     stdoutOffset,
		"nextStdoutOffset": nextOut,
		"stdoutTotalBytes": totalOut,
		"stderrOffset":     stderrOffset,
		"nextStderrOffset": nextErr,
		"stderrTotalBytes": totalErr,
	}
	if status != "running" {
		res["exitCode"] = exitCode
	}
	if outDropped {
		res["stdoutTruncated"] = true
	}
	if errDropped {
		res["stderrTruncated"] = true
	}
	if errMsg != "" {
		res["error"] = errMsg
	}
	return res
}

// waitDeliverable blocks until a read from the given offsets would return
// something, the job finishes, or the wait expires. It compares against what
// readFrom would actually hand out, not raw byte totals: a held-back partial
// UTF-8 rune or ANSI sequence counts as nothing new, so a follower polling
// with a wait does not spin while such a tail sits in the buffer.
func (j *execJob) waitDeliverable(ctx context.Context, outOff, errOff int64, maxBytes int, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		// Take the wake-up channels before checking, so a write that lands
		// between the check and the select still wakes us.
		chunkOut, _, _, _, outCh := j.stdout.readFrom(outOff, maxBytes, false)
		chunkErr, _, _, _, errCh := j.stderr.readFrom(errOff, maxBytes, false)
		if chunkOut != "" || chunkErr != "" {
			return nil
		}
		select {
		case <-outCh:
		case <-errCh:
		case <-j.doneCh:
			return nil
		case <-timer.C:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (m *Module) unregisterJob(id string) {
	m.mu.Lock()
	delete(m.jobs, id)
	m.mu.Unlock()
}

func (j *execJob) getKind() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.kind
}

func (j *execJob) setKind(k string) {
	j.mu.Lock()
	j.kind = k
	j.mu.Unlock()
}

func (m *Module) registerJob(job *execJob) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs == nil {
		m.jobs = map[string]*execJob{}
	}
	m.jobs[job.id] = job
	m.pruneFinishedJobsLocked()
}

func (m *Module) pruneFinishedJobsLocked() {
	var finished []*execJob
	for _, j := range m.jobs {
		j.mu.Lock()
		done := j.status != "running"
		j.mu.Unlock()
		if done {
			finished = append(finished, j)
		}
	}
	if len(finished) <= maxFinishedJobs {
		return
	}
	sort.Slice(finished, func(i, k int) bool {
		return finished[i].startedAt.Before(finished[k].startedAt)
	})
	for _, old := range finished[:len(finished)-maxFinishedJobs] {
		delete(m.jobs, old.id)
	}
}

func (m *Module) getJob(id string) (*execJob, error) {
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("jobId is required")
	}
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil {
		return nil, fmt.Errorf("unknown job %q", id)
	}
	return j, nil
}

func (m *Module) stopAllJobs() {
	m.mu.Lock()
	jobs := make([]*execJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		jobs = append(jobs, j)
	}
	m.mu.Unlock()
	for _, j := range jobs {
		j.kill()
	}
	// Give killed jobs a moment to exit and remove their temp files, so a
	// shutdown does not orphan them. Bounded: a wedged job must not hang Stop.
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for _, j := range jobs {
		select {
		case <-j.doneCh:
		case <-deadline.C:
			return
		}
	}
}

func (m *Module) startBackgroundExec(target, command, cwd string, timeoutMs, maxBytes int, agentName, entryID string) (any, error) {
	_, meta, err := m.startBackgroundExecJob(target, command, cwd, timeoutMs, maxBytes, true, agentName, entryID)
	if err != nil {
		return nil, err
	}
	return meta, nil
}

func (m *Module) startBackgroundExecJob(target, command, cwd string, timeoutMs, maxBytes int, isBackground bool, agentName, entryID string) (*execJob, map[string]any, error) {
	if command == "" {
		return nil, nil, errors.New("command is required")
	}
	bufMax := maxBytes
	if bufMax <= 0 {
		bufMax = defaultJobBufferBytes
	}

	var jobCtx context.Context
	var cancel context.CancelFunc
	if timeoutMs > 0 {
		jobCtx, cancel = context.WithTimeout(context.Background(), time.Duration(timeoutMs)*time.Millisecond)
	} else {
		jobCtx, cancel = context.WithCancel(context.Background())
	}

	kind := "sync"
	if isBackground {
		kind = "background"
	}
	jobID := fmt.Sprintf("job%d", m.nextSeq.Add(1))
	job := &execJob{
		id:        jobID,
		target:    target,
		command:   command,
		startedAt: time.Now(),
		stdout:    newJobBuffer(bufMax),
		stderr:    newJobBuffer(bufMax),
		cancel:    cancel,
		doneCh:    make(chan struct{}),
		kind:      kind,
		status:    "running",
	}

	headerTool := "exec"
	if isBackground {
		headerTool = "exec(bg:" + job.id + ")"
	}

	switch {
	case target == "local":
		disp, dispID := m.ensureExecDisplay("local", "AI Exec · local", "local", agentName, "", "")
		if dispID != "" {
			m.activity.setEntrySessionID(entryID, dispID)
		}
		m.registerJob(job)
		go m.runLocalBackground(jobCtx, job, cwd, headerTool, disp)
		return job, map[string]any{
			"jobId":      job.id,
			"target":     "local",
			"command":    command,
			"status":     "running",
			"background": true,
		}, nil

	case strings.HasPrefix(target, "adb:"):
		if m.deps.ADB == nil {
			cancel()
			return nil, nil, errors.New("ADB module unavailable")
		}
		serial := strings.TrimPrefix(target, "adb:")
		if serial == "" {
			cancel()
			return nil, nil, errors.New("serial is required")
		}
		disp, dispID := m.ensureExecDisplay("adb:"+serial, "AI Exec · adb "+serial, "adb:"+serial, agentName, "", serial)
		if dispID != "" {
			m.activity.setEntrySessionID(entryID, dispID)
		}
		m.registerJob(job)
		go m.runADBBackground(jobCtx, job, serial, headerTool, disp)
		return job, map[string]any{
			"jobId":      job.id,
			"target":     target,
			"command":    command,
			"status":     "running",
			"background": true,
		}, nil

	default:
		if m.deps.SSH == nil {
			cancel()
			return nil, nil, errors.New("SSH module unavailable")
		}
		sid, client, sess, err := m.openSSHExecSession(target, agentName)
		if err != nil {
			cancel()
			return nil, nil, err
		}
		_ = client
		targetLabel := sid
		machine := sid
		if m.deps.Terms != nil {
			if info, ok := m.deps.Terms.Get(sid); ok {
				if info.Title != "" {
					targetLabel = info.Title
				}
				if info.Machine != "" {
					machine = info.Machine
				}
			}
		}
		job.target = targetLabel
		disp, dispID := m.ensureExecDisplay("ssh:"+sid, "AI Exec · "+targetLabel, machine, agentName, sid, "")
		if dispID != "" {
			m.activity.setEntrySessionID(entryID, dispID)
		}
		m.registerJob(job)
		go m.runSSHBackgroundSession(jobCtx, job, sess, targetLabel, headerTool, disp)
		return job, map[string]any{
			"jobId":      job.id,
			"target":     targetLabel,
			"sessionId":  sid,
			"command":    command,
			"status":     "running",
			"background": true,
		}, nil
	}
}

// openSSHExecSession resolves target (sessionId or saved SSH profile name/ID),
// opens a new ssh.Session, and if the target is a saved SSH profile whose
// existing connection went stale, automatically reconnects once and retries.
func (m *Module) openSSHExecSession(target, agentName string) (string, *ssh.Client, *ssh.Session, error) {
	sid, err := m.resolveSessionTarget(target, agentName, true)
	if err != nil {
		return "", nil, nil, err
	}
	client, err := m.deps.SSH.Client(sid)
	if err == nil {
		sess, sessErr := client.NewSession()
		if sessErr == nil {
			return sid, client, sess, nil
		}
		err = sessErr
	}
	// If target refers to a saved SSH profile, forget the stale session and reconnect once.
	p, isProfile, pErr := m.findSSHProfile(target)
	if pErr != nil || !isProfile {
		return "", nil, nil, err
	}
	m.forgetSessionProfile(sid)
	if m.deps.Terms != nil {
		_ = m.deps.Terms.Close(sid)
	}
	newSID, recErr := m.autoConnectProfile(p, agentName)
	if recErr != nil {
		return "", nil, nil, fmt.Errorf("SSH session stale (%v); reconnect failed: %w", err, recErr)
	}
	client, err = m.deps.SSH.Client(newSID)
	if err != nil {
		return "", nil, nil, err
	}
	sess, err := client.NewSession()
	if err != nil {
		return "", nil, nil, err
	}
	return newSID, client, sess, nil
}

// execSyncOrDetach runs command synchronously up to timeoutMs. If it finishes
// in time, it returns the normal exitCode/stdout/stderr result (with ANSI
// stripped unless rawAnsi is true and head+tail truncation applied). If it is
// still running when timeoutMs elapses and killOnTimeout is false (default),
// it leaves the job running in the background and returns the partial output
// along with detached=true and jobId so the caller can inspect/wait/kill it
// via exec_job.
func (m *Module) execSyncOrDetach(ctx context.Context, target, command, cwd string, timeoutMs, maxBytes int, rawAnsi, killOnTimeout bool, agentName, entryID string) (any, error) {
	timeoutClamped := timeoutMs > 300000
	timeout, maxB := clampExecLimits(timeoutMs, maxBytes)
	bufCap := defaultJobBufferBytes
	if maxB > bufCap {
		bufCap = maxB
	}
	jobTimeoutMs := 0
	if killOnTimeout {
		jobTimeoutMs = int(timeout.Milliseconds())
	}
	job, meta, err := m.startBackgroundExecJob(target, command, cwd, jobTimeoutMs, bufCap, false, agentName, entryID)
	if err != nil {
		return nil, err
	}
	resTarget := job.target
	if sid, ok := meta["sessionId"].(string); ok && sid != "" {
		resTarget = sid
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-job.doneCh:
		m.unregisterJob(job.id)
		job.mu.Lock()
		status := job.status
		exitCode := job.exitCode
		errMsg := job.errMsg
		dur := job.durationMsLocked()
		job.mu.Unlock()
		if status == "failed" && errMsg != "" {
			return nil, errors.New(errMsg)
		}
		rawOut, bufOutTrunc := job.stdout.readAll()
		rawErr, bufErrTrunc := job.stderr.readAll()
		outStr, outTrunc := cleanAndTruncateHeadTail(rawOut, maxB, rawAnsi)
		errStr, errTrunc := cleanAndTruncateHeadTail(rawErr, maxB, rawAnsi)
		res := map[string]any{
			"target":          resTarget,
			"exitCode":        exitCode,
			"stdout":          outStr,
			"stderr":          errStr,
			"stdoutTruncated": bufOutTrunc || outTrunc,
			"stderrTruncated": bufErrTrunc || errTrunc,
			"timedOut":        status == "timed_out",
			"durationMs":      dur,
		}
		if sid, ok := meta["sessionId"]; ok {
			res["sessionId"] = sid
		}
		if timeoutClamped {
			res["timeoutClampedMs"] = 300000
		}
		return res, nil

	case <-timer.C:
		if killOnTimeout {
			job.kill()
			waitKill := time.NewTimer(2 * time.Second)
			select {
			case <-job.doneCh:
			case <-waitKill.C:
			}
			waitKill.Stop()
			m.unregisterJob(job.id)
			rawOut, bufOutTrunc := job.stdout.readAll()
			rawErr, bufErrTrunc := job.stderr.readAll()
			outStr, outTrunc := cleanAndTruncateHeadTail(rawOut, maxB, rawAnsi)
			errStr, errTrunc := cleanAndTruncateHeadTail(rawErr, maxB, rawAnsi)
			res := map[string]any{
				"target":          resTarget,
				"exitCode":        -1,
				"stdout":          outStr,
				"stderr":          errStr,
				"stdoutTruncated": bufOutTrunc || outTrunc,
				"stderrTruncated": bufErrTrunc || errTrunc,
				"timedOut":        true,
				"durationMs":      job.durationMs(),
			}
			if sid, ok := meta["sessionId"]; ok {
				res["sessionId"] = sid
			}
			return res, nil
		}
		// Auto-detach: keep the job running in the background and return partial output + jobId.
		job.setKind("detached")
		snap := job.snapshot(0, 0, maxB)
		job.advanceDelivered(int64Val(snap["nextStdoutOffset"]), int64Val(snap["nextStderrOffset"]))
		snap["stdout"] = stripANSIIfNeeded(strVal(snap["stdout"]), rawAnsi)
		snap["stderr"] = stripANSIIfNeeded(strVal(snap["stderr"]), rawAnsi)
		snap["timedOut"] = true
		snap["detached"] = true
		if sid, ok := meta["sessionId"]; ok {
			snap["sessionId"] = sid
		}
		if timeoutClamped {
			snap["timeoutClampedMs"] = 300000
		}
		return snap, nil

	case <-ctx.Done():
		job.kill()
		m.unregisterJob(job.id)
		return nil, ctx.Err()
	}
}

func (j *execJob) durationMsLocked() int64 {
	if !j.finishedAt.IsZero() {
		return j.finishedAt.Sub(j.startedAt).Milliseconds()
	}
	return time.Since(j.startedAt).Milliseconds()
}

// execTempPrefix names the private temp folders that hold Windows local exec
// scripts, so stale ones can be found and swept (see sweepStaleExecTemp).
const execTempPrefix = "ternterm-exec-"

// buildLocalCommand prepares a local shell command. The returned cleanup
// removes any temp files and is safe to call more than once.
//
// On Windows the user's command is written, unchanged, to script.ps1 (UTF-8
// with BOM, so PowerShell 5.1 reads it as UTF-8) in a private temp folder,
// and a short -Command prelude runs it. Keeping the user's text in its own
// file means:
//   - no 32 KB command-line limit;
//   - error positions point at the user's own line numbers;
//   - statements that must come first in a script ("using namespace",
//     "param", "#requires") work;
//   - "exit N" in the script returns N.
//
// Exit code: a terminating error prints only its message and exits 1;
// otherwise the script's exit code is $LASTEXITCODE, i.e. the last native
// program's exit code (or the value given to "exit"). A failing native
// command early in a script therefore still fails the run even if later
// cmdlets succeed, unless the script ends with an explicit "exit 0".
func buildLocalCommand(ctx context.Context, command, cwd string) (*exec.Cmd, func(), error) {
	noop := func() {}
	var cmd *exec.Cmd
	cleanup := noop
	if runtime.GOOS == "windows" {
		dir, err := os.MkdirTemp("", execTempPrefix+"*")
		if err != nil {
			return nil, noop, fmt.Errorf("create temp script dir: %w", err)
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
		scriptPath := filepath.Join(dir, "script.ps1")
		if err := os.WriteFile(scriptPath, []byte("\xef\xbb\xbf"+command), 0o600); err != nil {
			cleanup()
			return nil, noop, fmt.Errorf("write temp script: %w", err)
		}
		// PowerShell single-quoted strings escape ' by doubling it. The path
		// sits in $s so error positions show "& $s", not the long temp path.
		prelude := "[Console]::InputEncoding = [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); " +
			"$OutputEncoding = [Console]::OutputEncoding; " +
			"$s = '" + strings.ReplaceAll(scriptPath, "'", "''") + "'; " +
			"$global:LASTEXITCODE = 0; " +
			"try { & $s } catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }; " +
			"if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }"
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", prelude)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	if cwd != "" {
		cmd.Dir = cwd
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		cmd.Dir = home
	}
	return cmd, cleanup, nil
}

// sweepStaleExecTemp removes exec temp folders (and the single-file scripts
// older builds left) under dir that are older than maxAge. They are normally
// removed when the command ends; this catches ones orphaned when Ternterm
// exited mid-command.
func sweepStaleExecTemp(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, execTempPrefix) {
			continue
		}
		if !e.IsDir() && !strings.HasSuffix(name, ".ps1") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, name))
	}
}

func (m *Module) runLocalBackground(ctx context.Context, job *execJob, cwd, headerTool string, disp *execDisplay) {
	defer job.cancel()
	cmd, cleanup, err := buildLocalCommand(ctx, job.command, cwd)
	if err != nil {
		job.finish(-1, false, err)
		return
	}
	defer cleanup()
	outTarget := io.Writer(job.stdout)
	errTarget := io.Writer(job.stderr)
	if disp != nil {
		disp.WriteHeader(headerTool, "local", job.command)
		outTarget = io.MultiWriter(job.stdout, disp.StdoutWriter())
		errTarget = io.MultiWriter(job.stderr, disp.StderrWriter())
	}
	outW := newUTF8LineWriter(outTarget)
	errW := newUTF8LineWriter(errTarget)
	cmd.Stdout = outW
	cmd.Stderr = errW

	runErr := cmd.Run()
	_ = outW.Flush()
	_ = errW.Flush()
	// Remove the temp script before finish closes doneCh, so anyone waiting
	// on doneCh (stopAllJobs on shutdown) knows the folder is gone.
	cleanup()

	exitCode := 0
	timedOut := false
	var finalErr error
	if runErr != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			timedOut = true
			exitCode = -1
		} else if ee, ok := runErr.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else if ctx.Err() != nil {
			exitCode = -1
		} else {
			finalErr = runErr
			exitCode = -1
		}
	}
	job.finish(exitCode, timedOut, finalErr)
	if disp != nil {
		disp.WriteFooter(exitCode, timedOut, job.durationMs())
	}
}

func (m *Module) runSSHBackgroundSession(ctx context.Context, job *execJob, sess *ssh.Session, targetLabel, headerTool string, disp *execDisplay) {
	defer job.cancel()
	defer sess.Close()

	outTarget := io.Writer(job.stdout)
	errTarget := io.Writer(job.stderr)
	if disp != nil {
		disp.WriteHeader(headerTool, targetLabel, job.command)
		outTarget = io.MultiWriter(job.stdout, disp.StdoutWriter())
		errTarget = io.MultiWriter(job.stderr, disp.StderrWriter())
	}
	outW := newUTF8LineWriter(outTarget)
	errW := newUTF8LineWriter(errTarget)
	sess.Stdout = outW
	sess.Stderr = errW

	stop := context.AfterFunc(ctx, func() {
		_ = sess.Signal(ssh.SIGKILL)
		_ = sess.Close()
	})
	defer stop()

	runErr := sess.Run(job.command)
	_ = outW.Flush()
	_ = errW.Flush()

	exitCode := 0
	timedOut := false
	var finalErr error
	if runErr != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			timedOut = true
			exitCode = -1
		} else if ee, ok := runErr.(*ssh.ExitError); ok {
			exitCode = ee.ExitStatus()
		} else if ctx.Err() != nil {
			exitCode = -1
		} else {
			finalErr = runErr
			exitCode = -1
		}
	}
	job.finish(exitCode, timedOut, finalErr)
	if disp != nil {
		disp.WriteFooter(exitCode, timedOut, job.durationMs())
	}
}

func (m *Module) runADBBackground(ctx context.Context, job *execJob, serial, headerTool string, disp *execDisplay) {
	defer job.cancel()
	outTarget := io.Writer(job.stdout)
	errTarget := io.Writer(job.stderr)
	if disp != nil {
		disp.WriteHeader(headerTool, serial, job.command)
		outTarget = io.MultiWriter(job.stdout, disp.StdoutWriter())
		errTarget = io.MultiWriter(job.stderr, disp.StderrWriter())
	}
	res, err := m.deps.ADB.ExecStream(ctx, serial, job.command, 0, outTarget, errTarget)
	if err != nil {
		job.finish(-1, errors.Is(ctx.Err(), context.DeadlineExceeded), err)
		if disp != nil {
			disp.WriteFooter(-1, errors.Is(ctx.Err(), context.DeadlineExceeded), job.durationMs())
		}
		return
	}
	job.finish(res.ExitCode, res.TimedOut, nil)
	if disp != nil {
		disp.WriteFooter(res.ExitCode, res.TimedOut, job.durationMs())
	}
}

func (m *Module) execJobTool(ctx context.Context, args map[string]any) (any, error) {
	action := strArg(args, "action")
	switch action {
	case "list":
		includeAll := boolArg(args, "all", false)
		m.mu.Lock()
		jobs := make([]*execJob, 0, len(m.jobs))
		for _, j := range m.jobs {
			if !includeAll && j.getKind() == "sync" {
				continue
			}
			jobs = append(jobs, j)
		}
		m.mu.Unlock()
		sort.Slice(jobs, func(i, k int) bool {
			return jobs[i].startedAt.Before(jobs[k].startedAt)
		})
		out := make([]map[string]any, 0, len(jobs))
		for _, j := range jobs {
			out = append(out, j.summary())
		}
		return map[string]any{"jobs": out}, nil

	case "read":
		job, err := m.getJob(strArg(args, "jobId"))
		if err != nil {
			return nil, err
		}
		outOff := int64(intArg(args, "stdoutOffset", 0))
		errOff := int64(intArg(args, "stderrOffset", 0))
		if boolArg(args, "fromLast", false) {
			outOff, errOff = job.deliveredOffsets()
		}
		maxBytes := intArg(args, "maxBytes", 65536)
		if maxBytes <= 0 {
			maxBytes = 65536
		}
		if maxBytes > 1024*1024 {
			maxBytes = 1024 * 1024
		}
		waitMs := intArg(args, "timeoutMs", 0)
		if waitMs > 300000 {
			waitMs = 300000
		}
		if waitMs > 0 {
			if err := job.waitDeliverable(ctx, outOff, errOff, maxBytes, time.Duration(waitMs)*time.Millisecond); err != nil {
				return nil, err
			}
		}
		rawAnsi := boolArg(args, "rawAnsi", false)
		snap := job.snapshot(outOff, errOff, maxBytes)
		job.advanceDelivered(int64Val(snap["nextStdoutOffset"]), int64Val(snap["nextStderrOffset"]))
		snap["stdout"] = stripANSIIfNeeded(strVal(snap["stdout"]), rawAnsi)
		snap["stderr"] = stripANSIIfNeeded(strVal(snap["stderr"]), rawAnsi)
		return snap, nil

	case "wait":
		job, err := m.getJob(strArg(args, "jobId"))
		if err != nil {
			return nil, err
		}
		outOff := int64(intArg(args, "stdoutOffset", 0))
		errOff := int64(intArg(args, "stderrOffset", 0))
		if boolArg(args, "fromLast", false) {
			outOff, errOff = job.deliveredOffsets()
		}
		maxBytes := intArg(args, "maxBytes", 65536)
		if maxBytes <= 0 {
			maxBytes = 65536
		}
		if maxBytes > 1024*1024 {
			maxBytes = 1024 * 1024
		}
		timeoutMs := intArg(args, "timeoutMs", 30000)
		if timeoutMs <= 0 {
			timeoutMs = 30000
		}
		if timeoutMs > 300000 {
			timeoutMs = 300000
		}
		timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
		select {
		case <-job.doneCh:
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		}
		timer.Stop()
		rawAnsi := boolArg(args, "rawAnsi", false)
		snap := job.snapshot(outOff, errOff, maxBytes)
		job.advanceDelivered(int64Val(snap["nextStdoutOffset"]), int64Val(snap["nextStderrOffset"]))
		snap["stdout"] = stripANSIIfNeeded(strVal(snap["stdout"]), rawAnsi)
		snap["stderr"] = stripANSIIfNeeded(strVal(snap["stderr"]), rawAnsi)
		return snap, nil

	case "kill":
		job, err := m.getJob(strArg(args, "jobId"))
		if err != nil {
			return nil, err
		}
		job.kill()
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-job.doneCh:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		return job.summary(), nil

	default:
		return nil, fmt.Errorf("invalid exec_job action %q (expected list, read, wait, or kill)", action)
	}
}
