// Package testsshd is a tiny in-process SSH + SFTP server for tests and for
// `go run ./cmd/devsshd`. It is NOT a production server: one user, password
// auth only, a throwaway host key.
package testsshd

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strings"
	"sync"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// ShellFunc serves an interactive "shell" request on ch. Window-size changes
// arrive on resize as (cols, rows).
type ShellFunc func(ch ssh.Channel, cols, rows int, resize <-chan [2]int)

type Config struct {
	Addr     string // default 127.0.0.1:0
	User     string
	Password string
	// AuthorizedKey may log in too, when set.
	AuthorizedKey ssh.PublicKey
	// SFTPRoot is the directory served over SFTP (its working directory).
	SFTPRoot string
	// Shell handles "shell" requests; nil = echo everything back with "echo:".
	Shell ShellFunc
	// HostKey is the server's key; nil = a new random key.
	HostKey ssh.Signer
	// Exec handles "exec" requests and returns the exit status; nil = every
	// command fails with 127 ("not found").
	Exec ExecFunc
}

// ExecFunc runs one command for an "exec" request.
type ExecFunc func(cmd string, stdin io.Reader, stdout, stderr io.Writer) int

type Server struct {
	ln      net.Listener
	HostKey ssh.PublicKey
	wg      sync.WaitGroup
}

func (s *Server) Port() int    { return s.ln.Addr().(*net.TCPAddr).Port }
func (s *Server) Addr() string { return s.ln.Addr().String() }
func (s *Server) Close() error { err := s.ln.Close(); s.wg.Wait(); return err }

func Start(cfg Config) (*Server, error) {
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:0"
	}
	if cfg.Shell == nil {
		cfg.Shell = EchoShell
	}
	signer := cfg.HostKey
	if signer == nil {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		if signer, err = ssh.NewSignerFromKey(priv); err != nil {
			return nil, err
		}
	}
	sc := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == cfg.User && string(pw) == cfg.Password {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	if cfg.AuthorizedKey != nil {
		sc.PublicKeyCallback = func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == cfg.User && bytes.Equal(key.Marshal(), cfg.AuthorizedKey.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("denied")
		}
	}
	sc.AddHostKey(signer)
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, HostKey: signer.PublicKey()}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go serveConn(nc, sc, cfg)
		}
	}()
	return s, nil
}

func serveConn(nc net.Conn, sc *ssh.ServerConfig, cfg Config) {
	conn, chans, reqs, err := ssh.NewServerConn(nc, sc)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	for nch := range chans {
		if nch.ChannelType() != "session" {
			nch.Reject(ssh.UnknownChannelType, "only sessions")
			continue
		}
		ch, creqs, err := nch.Accept()
		if err != nil {
			continue
		}
		go serveSession(ch, creqs, cfg)
	}
}

func serveSession(ch ssh.Channel, reqs <-chan *ssh.Request, cfg Config) {
	cols, rows := 80, 24
	resize := make(chan [2]int, 8)
	started := false
	for r := range reqs {
		switch r.Type {
		case "pty-req":
			var p struct {
				Term          string
				Cols, Rows    uint32
				Width, Height uint32
				Modes         string
			}
			if ssh.Unmarshal(r.Payload, &p) == nil {
				cols, rows = int(p.Cols), int(p.Rows)
			}
			r.Reply(true, nil)
		case "window-change":
			var p struct{ Cols, Rows, W, H uint32 }
			if ssh.Unmarshal(r.Payload, &p) == nil {
				select {
				case resize <- [2]int{int(p.Cols), int(p.Rows)}:
				default:
				}
			}
			r.Reply(false, nil)
		case "shell":
			r.Reply(!started, nil)
			if !started {
				started = true
				go cfg.Shell(ch, cols, rows, resize)
			}
		case "subsystem":
			var p struct{ Name string }
			ssh.Unmarshal(r.Payload, &p)
			if p.Name != "sftp" || started {
				r.Reply(false, nil)
				continue
			}
			started = true
			r.Reply(true, nil)
			go func() {
				defer ch.Close()
				var opts []sftp.ServerOption
				if cfg.SFTPRoot != "" {
					opts = append(opts, sftp.WithServerWorkingDirectory(cfg.SFTPRoot))
				}
				srv, err := sftp.NewServer(ch, opts...)
				if err != nil {
					return
				}
				if err := srv.Serve(); err == io.EOF {
					srv.Close()
				}
			}()
		case "exec":
			var p struct{ Cmd string }
			ssh.Unmarshal(r.Payload, &p)
			r.Reply(true, nil)
			go func() {
				code := 127
				if cfg.Exec != nil {
					code = cfg.Exec(p.Cmd, ch, ch, ch.Stderr())
				}
				ch.CloseWrite()
				ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{uint32(code)}))
				ch.Close()
			}()
		default:
			r.Reply(false, nil)
		}
	}
}

// EchoShell writes back every chunk prefixed with "echo:"; "exit" ends it.
func EchoShell(ch ssh.Channel, _, _ int, _ <-chan [2]int) {
	buf := make([]byte, 1024)
	for {
		n, err := ch.Read(buf)
		if err != nil {
			return
		}
		ch.Write([]byte("echo:" + string(buf[:n])))
		if strings.Contains(string(buf[:n]), "exit") {
			ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{0}))
			ch.Close()
			return
		}
	}
}
