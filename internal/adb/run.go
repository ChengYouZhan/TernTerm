package adb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// errNoShellV2 means the device is too old for the shell v2 protocol
// (Android < 7), so commands can't stream stdin or report exit codes.
var errNoShellV2 = errors.New("adb: device does not support shell protocol v2")

// run executes a shell command on the device without a pty. stdin (may be
// nil) is streamed in; stdout (may be nil) receives the command's output.
// A non-zero exit returns an error carrying the command's stderr.
func run(ctx context.Context, addr, serial, cmd string, stdin io.Reader, stdout io.Writer) error {
	c, err := dialDevice(ctx, addr, serial)
	if err != nil {
		return err
	}
	if err := c.call("shell,v2,raw:" + cmd); err != nil {
		c.Close()
		if stdin != nil || stdout != nil {
			return errNoShellV2
		}
		return runLegacy(ctx, addr, serial, cmd)
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()

	if stdin == nil {
		// Best-effort: a fast command may already have sent stdout + idExit
		// and closed the socket before we send idCloseStdin (EPIPE on Linux).
		_ = writePacket(c.Conn, idCloseStdin, nil)
	} else {
		go func() {
			buf := make([]byte, 32*1024)
			for {
				n, rerr := stdin.Read(buf)
				if n > 0 {
					if writePacket(c.Conn, idStdin, buf[:n]) != nil {
						return
					}
				}
				if rerr != nil {
					writePacket(c.Conn, idCloseStdin, nil)
					return
				}
			}
		}()
	}

	var stderr bytes.Buffer
	for {
		id, data, err := readPacket(c)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		switch id {
		case idStdout:
			if stdout != nil {
				if _, err := stdout.Write(data); err != nil {
					return err
				}
			}
		case idStderr:
			if stderr.Len() < 4096 {
				stderr.Write(data)
			}
		case idExit:
			code := 0
			if len(data) > 0 {
				code = int(data[0])
			}
			if code == 0 {
				return nil
			}
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				return fmt.Errorf("%s", firstLine(msg))
			}
			return fmt.Errorf("%s: exit status %d", cmd, code)
		}
	}
}

// runLegacy runs a command that normally prints nothing (mkdir, mv, rm) on an
// old device via "exec:"; any output is treated as the error message.
func runLegacy(ctx context.Context, addr, serial, cmd string) error {
	c, err := dialDevice(ctx, addr, serial)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.call("exec:" + cmd + " 2>&1"); err != nil {
		return err
	}
	out, err := io.ReadAll(io.LimitReader(c, 4096))
	if err != nil {
		return err
	}
	if msg := strings.TrimSpace(string(out)); msg != "" {
		return fmt.Errorf("%s", firstLine(msg))
	}
	return nil
}

// ExecResult holds the captured outcome of a non-interactive ADB command. On
// devices without shell v2 (Android < 7) stderr is merged into Stdout.
type ExecResult struct {
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	ExitCode        int    `json:"exitCode"`
	StdoutTruncated bool   `json:"stdoutTruncated"`
	StderrTruncated bool   `json:"stderrTruncated"`
	TimedOut        bool   `json:"timedOut"`
	DurationMs      int64  `json:"durationMs"`
}

type limitedBuf struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (b *limitedBuf) Write(p []byte) (int, error) {
	if b.max <= 0 {
		return b.buf.Write(p)
	}
	rem := b.max - b.buf.Len()
	if rem <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		b.truncated = true
		_, _ = b.buf.Write(p[:rem])
		return len(p), nil
	}
	return b.buf.Write(p)
}

func execV2(ctx context.Context, addr, serial, cmd string, maxBytes int) (ExecResult, error) {
	return execV2Stream(ctx, addr, serial, cmd, maxBytes, nil, nil)
}

func execV2Stream(ctx context.Context, addr, serial, cmd string, maxBytes int, onStdout, onStderr io.Writer) (ExecResult, error) {
	start := time.Now()
	if maxBytes <= 0 {
		maxBytes = 65536
	}
	c, err := dialDevice(ctx, addr, serial)
	if err != nil {
		return ExecResult{}, err
	}
	if err := c.call("shell,v2,raw:" + cmd); err != nil {
		// Android < 7: no shell v2, so no separate stderr or exit status.
		// Fall back to the legacy services (see execLegacyStream).
		c.Close()
		return execLegacyStream(ctx, addr, serial, cmd, maxBytes, onStdout, start)
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	_ = writePacket(c.Conn, idCloseStdin, nil)

	stdout := &limitedBuf{max: maxBytes}
	stderr := &limitedBuf{max: maxBytes}
	res := ExecResult{ExitCode: -1}
	for {
		id, data, err := readPacket(c)
		if err != nil {
			res.Stdout = stdout.buf.String()
			res.Stderr = stderr.buf.String()
			res.StdoutTruncated = stdout.truncated
			res.StderrTruncated = stderr.truncated
			res.DurationMs = time.Since(start).Milliseconds()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				res.TimedOut = true
				return res, nil
			}
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			return res, err
		}
		switch id {
		case idStdout:
			_, _ = stdout.Write(data)
			if onStdout != nil {
				_, _ = onStdout.Write(data)
			}
		case idStderr:
			_, _ = stderr.Write(data)
			if onStderr != nil {
				_, _ = onStderr.Write(data)
			}
		case idExit:
			res.ExitCode = 0
			if len(data) > 0 {
				res.ExitCode = int(data[0])
			}
			res.Stdout = stdout.buf.String()
			res.Stderr = stderr.buf.String()
			res.StdoutTruncated = stdout.truncated
			res.StderrTruncated = stderr.truncated
			res.DurationMs = time.Since(start).Milliseconds()
			return res, nil
		}
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
