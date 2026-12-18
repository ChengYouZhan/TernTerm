package mcp

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// newSyntheticJob builds a job whose output the test writes directly, so job
// reads are deterministic and need no real process.
func newSyntheticJob(id string) *execJob {
	return &execJob{
		id:      id,
		target:  "local",
		command: "synthetic",
		stdout:  newJobBuffer(4 * 1024 * 1024),
		stderr:  newJobBuffer(4 * 1024 * 1024),
		doneCh:  make(chan struct{}),
		kind:    "background",
		status:  "running",
	}
}

func TestCLIJobFollowAndWaitDrainFinishedJob(t *testing.T) {
	mod, _, url, token := startTestMCP(t)
	baseURL := strings.TrimSuffix(url, "/mcp")

	// ~300 KB of output: several times the 64 KB per-read cap.
	var want strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&want, "line%05d xxxxxxxx\n", i)
	}
	for _, id := range []string{"job-follow-drain", "job-wait-drain"} {
		job := newSyntheticJob(id)
		mod.registerJob(job)
		_, _ = job.stdout.Write([]byte(want.String()))
		job.finish(0, false, nil)
	}

	run := func(args ...string) (int, string) {
		var outBuf, errBuf bytes.Buffer
		full := append([]string{"--url", baseURL, "--token", token}, args...)
		code := RunCLI(t.TempDir(), full, strings.NewReader(""), &outBuf, &errBuf)
		return code, outBuf.String()
	}

	if code, out := run("job", "follow", "job-follow-drain"); code != 0 || out != want.String() {
		t.Fatalf("job follow: code=%d got %d bytes, want %d", code, len(out), want.Len())
	}
	if code, out := run("job", "wait", "job-wait-drain"); code != 0 || out != want.String() {
		t.Fatalf("job wait: code=%d got %d bytes, want %d", code, len(out), want.Len())
	}
}

func TestJobReadWaitIgnoresHeldBackTail(t *testing.T) {
	m := &Module{}
	job := newSyntheticJob("job-tail")
	m.registerJob(job)
	// An unfinished CSI sequence is held back by readFrom, so there is nothing
	// deliverable: a read with a wait must actually wait, not return at once.
	_, _ = job.stdout.Write([]byte("\x1b["))

	start := time.Now()
	res, err := m.execJobTool(context.Background(), map[string]any{"action": "read", "jobId": "job-tail", "timeoutMs": 300})
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 250*time.Millisecond {
		t.Fatalf("read returned after %v; want it to wait for deliverable output", elapsed)
	}
	if s := strVal(res.(map[string]any)["stdout"]); s != "" {
		t.Fatalf("expected no output, got %q", s)
	}

	// Completing the sequence mid-wait wakes the reader with the text.
	go func() {
		time.Sleep(50 * time.Millisecond)
		_, _ = job.stdout.Write([]byte("31mred\n"))
	}()
	start = time.Now()
	res, err = m.execJobTool(context.Background(), map[string]any{"action": "read", "jobId": "job-tail", "timeoutMs": 2000, "fromLast": true})
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("read did not wake on new output (took %v)", elapsed)
	}
	if s := strVal(res.(map[string]any)["stdout"]); s != "red\n" {
		t.Fatalf("expected %q, got %q", "red\n", s)
	}
}
