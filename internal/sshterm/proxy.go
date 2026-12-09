package sshterm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"ternterm/internal/osutil"
)

// splitCommandLine parses a ProxyCommand string into executable + arguments,
// supporting single and double quotes without invoking a shell.
func splitCommandLine(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inToken := false
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			// Allow escaping \" inside double quotes while preserving Windows backslashes.
			if quote == '"' && c == '\\' && i+1 < len(s) && s[i+1] == '"' {
				i++
				cur.WriteByte('"')
				continue
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case ' ', '\t', '\r', '\n':
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		case '"', '\'':
			quote = c
			inToken = true
		default:
			cur.WriteByte(c)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unclosed quote in ProxyCommand")
	}
	if inToken {
		args = append(args, cur.String())
	}
	if len(args) == 0 {
		return nil, errors.New("empty ProxyCommand")
	}
	return args, nil
}

// expandProxyArg replaces %h (host), %p (port), and %% (literal %) inside one
// argument after splitting, so hostnames can never inject extra arguments.
func expandProxyArg(arg, host string, port int) string {
	if !strings.ContainsRune(arg, '%') {
		return arg
	}
	portStr := strconv.Itoa(port)
	var b strings.Builder
	b.Grow(len(arg))
	for i := 0; i < len(arg); i++ {
		if arg[i] == '%' && i+1 < len(arg) {
			switch arg[i+1] {
			case 'h':
				b.WriteString(host)
				i++
				continue
			case 'p':
				b.WriteString(portStr)
				i++
				continue
			case '%':
				b.WriteByte('%')
				i++
				continue
			}
		}
		b.WriteByte(arg[i])
	}
	return b.String()
}

type cappedBuffer struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.buf.Len() < c.max {
		rem := c.max - c.buf.Len()
		if len(p) > rem {
			c.buf.Write(p[:rem])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.TrimSpace(c.buf.String())
}

// proxyConn adapts a ProxyCommand subprocess's stdin/stdout into a net.Conn
// for ssh.NewClientConn.
type proxyConn struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr *cappedBuffer
	remote net.Addr
	once   sync.Once
}

type proxyAddr string

func (a proxyAddr) Network() string { return "proxy" }
func (a proxyAddr) String() string  { return string(a) }

func dialProxyCommand(ctx context.Context, tmpl, host string, port int) (*proxyConn, error) {
	parts, err := splitCommandLine(tmpl)
	if err != nil {
		return nil, err
	}
	exe := expandProxyArg(parts[0], host, port)
	// osutil.LookPath also checks Homebrew & co.: apps launched from the
	// macOS Dock don't inherit the shell's PATH (no /opt/homebrew/bin).
	resolved, err := osutil.LookPath(exe)
	if err != nil {
		return nil, fmt.Errorf("proxy command %q not found in PATH or common install folders (use its full path in a custom ProxyCommand): %w", exe, err)
	}
	args := make([]string, len(parts)-1)
	for i, a := range parts[1:] {
		args[i] = expandProxyArg(a, host, port)
	}

	cmd := exec.CommandContext(ctx, resolved, args...)
	hideProxyWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &cappedBuffer{max: 2048}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start proxy command %q: %w", exe, err)
	}
	return &proxyConn{
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		remote: proxyAddr(net.JoinHostPort(host, strconv.Itoa(port))),
	}, nil
}

func (p *proxyConn) Read(b []byte) (int, error)  { return p.stdout.Read(b) }
func (p *proxyConn) Write(b []byte) (int, error) { return p.stdin.Write(b) }

func (p *proxyConn) Close() error {
	p.once.Do(func() {
		_ = p.stdin.Close()
		_ = p.stdout.Close()
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		_ = p.cmd.Wait()
	})
	return nil
}

func (p *proxyConn) LocalAddr() net.Addr                { return proxyAddr("local") }
func (p *proxyConn) RemoteAddr() net.Addr               { return p.remote }
func (p *proxyConn) SetDeadline(time.Time) error        { return nil }
func (p *proxyConn) SetReadDeadline(time.Time) error    { return nil }
func (p *proxyConn) SetWriteDeadline(time.Time) error   { return nil }
func (p *proxyConn) Stderr() string                     { return p.stderr.String() }
