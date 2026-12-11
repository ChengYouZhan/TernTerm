package adb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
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

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
