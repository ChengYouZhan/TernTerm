package sshfwd

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"ternterm/internal/config"
)

type fakeProvider struct {
	clients map[string]*ssh.Client
}

func (f *fakeProvider) Client(id string) (*ssh.Client, error) {
	c, ok := f.clients[id]
	if !ok {
		return nil, errors.New("no session")
	}
	return c, nil
}

// startEchoServer starts a local TCP server that echoes everything back.
func startEchoServer(t *testing.T) (host string, port int, closeFn func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port, func() { _ = ln.Close() }
}

// startForwardSSHServer starts an in-process SSH server supporting direct-tcpip
// (for -L / -D) and tcpip-forward (for -R).
func startForwardSSHServer(t *testing.T) (*ssh.Client, func()) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	scfg := &ssh.ServerConfig{NoClientAuth: true}
	scfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go handleSSHConn(raw, scfg)
		}
	}()

	client, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	return client, func() {
		_ = client.Close()
		_ = ln.Close()
	}
}

func handleSSHConn(raw net.Conn, scfg *ssh.ServerConfig) {
	sconn, chans, reqs, err := ssh.NewServerConn(raw, scfg)
	if err != nil {
		return
	}
	defer sconn.Close()

	// Handle tcpip-forward global requests (for -R).
	go func() {
		type fwdReq struct {
			Addr string
			Port uint32
		}
		type fwdResp struct {
			Port uint32
		}
		type fwdOpen struct {
			DestAddr   string
			DestPort   uint32
			OriginAddr string
			OriginPort uint32
		}
		var listeners []net.Listener
		defer func() {
			for _, l := range listeners {
				_ = l.Close()
			}
		}()
		for req := range reqs {
			if req.Type != "tcpip-forward" {
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
				continue
			}
			var r fwdReq
			if err := ssh.Unmarshal(req.Payload, &r); err != nil {
				_ = req.Reply(false, nil)
				continue
			}
			ln, err := net.Listen("tcp", net.JoinHostPort(r.Addr, strconv.Itoa(int(r.Port))))
			if err != nil {
				_ = req.Reply(false, nil)
				continue
			}
			listeners = append(listeners, ln)
			boundPort := uint32(ln.Addr().(*net.TCPAddr).Port)
			_ = req.Reply(true, ssh.Marshal(&fwdResp{Port: boundPort}))
			go func(l net.Listener, destAddr string, destPort uint32) {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					go func(conn net.Conn) {
						defer conn.Close()
						orig := conn.RemoteAddr().(*net.TCPAddr)
						ch, rqs, err := sconn.OpenChannel("forwarded-tcpip", ssh.Marshal(&fwdOpen{
							DestAddr:   destAddr,
							DestPort:   destPort,
							OriginAddr: orig.IP.String(),
							OriginPort: uint32(orig.Port),
						}))
						if err != nil {
							return
						}
						go ssh.DiscardRequests(rqs)
						defer ch.Close()
						done := make(chan struct{}, 2)
						go func() { _, _ = io.Copy(ch, conn); done <- struct{}{} }()
						go func() { _, _ = io.Copy(conn, ch); done <- struct{}{} }()
						<-done
					}(c)
				}
			}(ln, r.Addr, boundPort)
		}
	}()

	// Handle direct-tcpip channels (for -L and -D).
	type directPayload struct {
		DestAddr   string
		DestPort   uint32
		OriginAddr string
		OriginPort uint32
	}
	for newCh := range chans {
		if newCh.ChannelType() != "direct-tcpip" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		var p directPayload
		if err := ssh.Unmarshal(newCh.ExtraData(), &p); err != nil {
			_ = newCh.Reject(ssh.Prohibited, "bad payload")
			continue
		}
		remote, err := net.DialTimeout("tcp", net.JoinHostPort(p.DestAddr, strconv.Itoa(int(p.DestPort))), 5*time.Second)
		if err != nil {
			_ = newCh.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		ch, rqs, err := newCh.Accept()
		if err != nil {
			_ = remote.Close()
			continue
		}
		go ssh.DiscardRequests(rqs)
		go func() {
			defer remote.Close()
			defer ch.Close()
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(remote, ch); done <- struct{}{} }()
			go func() { _, _ = io.Copy(ch, remote); done <- struct{}{} }()
			<-done
		}()
	}
}

func TestLocalRemoteDynamicForwards(t *testing.T) {
	echoHost, echoPort, closeEcho := startEchoServer(t)
	defer closeEcho()

	client, closeSSH := startForwardSSHServer(t)
	defer closeSSH()

	mod := New(&fakeProvider{clients: map[string]*ssh.Client{"s1": client}}, nil)
	if err := mod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer mod.Stop()

	// 1. Local forward (-L)
	loc, err := mod.Add("s1", config.ForwardRule{
		Name:       "echo-local",
		Kind:       "local",
		BindHost:   "127.0.0.1",
		BindPort:   0,
		TargetHost: echoHost,
		TargetPort: echoPort,
	})
	if err != nil {
		t.Fatalf("local Add: %v", err)
	}
	verifyEcho(t, fmt.Sprintf("127.0.0.1:%d", loc.Rule.BindPort), "hello-local")

	// 2. Dynamic SOCKS5 (-D)
	dyn, err := mod.Add("s1", config.ForwardRule{
		Name:     "socks",
		Kind:     "dynamic",
		BindHost: "127.0.0.1",
		BindPort: 0,
	})
	if err != nil {
		t.Fatalf("dynamic Add: %v", err)
	}
	verifySOCKS5Echo(t, fmt.Sprintf("127.0.0.1:%d", dyn.Rule.BindPort), echoHost, echoPort, "hello-socks5")

	// 3. Remote forward (-R)
	rem, err := mod.Add("s1", config.ForwardRule{
		Name:       "echo-remote",
		Kind:       "remote",
		BindHost:   "127.0.0.1",
		BindPort:   0,
		TargetHost: echoHost,
		TargetPort: echoPort,
	})
	if err != nil {
		t.Fatalf("remote Add: %v", err)
	}
	verifyEcho(t, fmt.Sprintf("127.0.0.1:%d", rem.Rule.BindPort), "hello-remote")

	if got := len(mod.List("s1")); got != 3 {
		t.Fatalf("expected 3 tunnels, got %d", got)
	}

	// Remove one
	if err := mod.Remove(loc.ID); err != nil {
		t.Fatal(err)
	}
	if got := len(mod.List("s1")); got != 2 {
		t.Fatalf("expected 2 tunnels after Remove, got %d", got)
	}

	// CloseSession tears down the rest
	mod.CloseSession("s1")
	if got := len(mod.List("")); got != 0 {
		t.Fatalf("expected 0 tunnels after CloseSession, got %d", got)
	}
}

func verifyEcho(t *testing.T, addr, payload string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(c, payload); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != payload {
		t.Fatalf("got %q, want %q", string(buf), payload)
	}
}

func verifySOCKS5Echo(t *testing.T, proxyAddr, targetHost string, targetPort int, payload string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial socks5 %s: %v", proxyAddr, err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))

	// Greeting
	if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatal(err)
	}
	var resp [2]byte
	if _, err := io.ReadFull(c, resp[:]); err != nil {
		t.Fatal(err)
	}
	if resp[0] != 0x05 || resp[1] != 0x00 {
		t.Fatalf("bad socks5 greeting reply: %v", resp)
	}

	// CONNECT using domain name
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(targetHost))}
	req = append(req, []byte(targetHost)...)
	var pb [2]byte
	binary.BigEndian.PutUint16(pb[:], uint16(targetPort))
	req = append(req, pb[:]...)
	if _, err := c.Write(req); err != nil {
		t.Fatal(err)
	}
	var rep [10]byte
	if _, err := io.ReadFull(c, rep[:]); err != nil {
		t.Fatal(err)
	}
	if rep[1] != 0x00 {
		t.Fatalf("socks5 connect failed with code %d", rep[1])
	}

	if _, err := io.WriteString(c, payload); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != payload {
		t.Fatalf("got %q, want %q", string(buf), payload)
	}
}
