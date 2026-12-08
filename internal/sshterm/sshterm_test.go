package sshterm

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"freextern/internal/config"
	"freextern/internal/secrets"
	"freextern/internal/terminal"
	"freextern/internal/testsshd"
)

func startServer(t *testing.T) *testsshd.Server {
	t.Helper()
	s, err := testsshd.Start(testsshd.Config{User: "u", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

type collector struct{ data chan string }

func (c collector) Emit(name string, data ...any) {
	if strings.HasPrefix(name, "term:data:") {
		b, _ := base64.StdEncoding.DecodeString(data[0].(string))
		c.data <- string(b)
	}
}

func newModule(t *testing.T) (*Module, collector, *secrets.Memory) {
	store, err := config.OpenPath(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	col := collector{data: make(chan string, 16)}
	sec := &secrets.Memory{}
	m := New(terminal.NewManager(col), store, sec)
	m.Start(context.Background())
	return m, col, sec
}

func TestConnectAsksForHostKeyThenRemembers(t *testing.T) {
	srv := startServer(t)
	m, col, _ := newModule(t)
	opts := Options{Host: "127.0.0.1", Port: srv.Port(), User: "u", Auth: "password", Password: "pw"}

	// 1st: unknown host -> prompt, no session.
	res, err := m.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.HostKey == nil || res.Session != nil {
		t.Fatalf("want host key prompt, got %+v", res)
	}
	if res.HostKey.Fingerprint != ssh.FingerprintSHA256(srv.HostKey) || res.HostKey.Changed {
		t.Fatalf("prompt = %+v", res.HostKey)
	}

	// 2nd: user accepted -> session works.
	opts.AcceptHostKey = res.HostKey.Fingerprint
	res, err = m.Connect(opts)
	if err != nil || res.Session == nil {
		t.Fatalf("connect after accept: %+v, %v", res, err)
	}
	if err := m.terms.Write(res.Session.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-col.data:
		if got != "echo:hi" {
			t.Errorf("output = %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no output from ssh session")
	}
	if _, err := m.Client(res.Session.ID); err != nil {
		t.Errorf("Client(): %v", err)
	}

	// Closing the tab drops the shared client.
	m.terms.Close(res.Session.ID)
	if _, err := m.Client(res.Session.ID); err == nil {
		t.Error("client still registered after close")
	}

	// 3rd: host now in known_hosts -> connects without AcceptHostKey.
	opts.AcceptHostKey = ""
	res, err = m.Connect(opts)
	if err != nil || res.Session == nil {
		t.Fatalf("connect to known host: %+v, %v", res, err)
	}
	m.Stop()
}

func TestWrongPasswordFails(t *testing.T) {
	srv := startServer(t)
	m, _, _ := newModule(t)
	opts := Options{Host: "127.0.0.1", Port: srv.Port(), User: "u", Auth: "password", Password: "nope",
		AcceptHostKey: ssh.FingerprintSHA256(srv.HostKey)}
	if _, err := m.Connect(opts); err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Fatalf("err = %v", err)
	}
}

func TestChangedHostKeyIsRefused(t *testing.T) {
	srv := startServer(t)
	m, _, _ := newModule(t)
	// Pretend we previously trusted a different key for this host.
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	other, _ := ssh.NewSignerFromKey(otherPriv)
	path, _ := m.knownHostsPath()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(srv.Port()))
	if err := m.appendKnownHost(path, addr, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: srv.Port()}, other.PublicKey()); err != nil {
		t.Fatal(err)
	}
	res, err := m.Connect(Options{Host: "127.0.0.1", Port: srv.Port(), User: "u", Password: "pw",
		AcceptHostKey: ssh.FingerprintSHA256(srv.HostKey)})
	if err != nil {
		t.Fatal(err)
	}
	if res.HostKey == nil || !res.HostKey.Changed || res.Session != nil {
		t.Fatalf("want refused changed key, got %+v", res)
	}
	if len(res.HostKey.OldFingerprints) != 1 || res.HostKey.OldFingerprints[0] != ssh.FingerprintSHA256(other.PublicKey()) {
		t.Fatalf("old fingerprints = %v", res.HostKey.OldFingerprints)
	}

	// AcceptHostKey must NOT override a changed key; ReplaceHostKey for a
	// different fingerprint must not either.
	res, _ = m.Connect(Options{Host: "127.0.0.1", Port: srv.Port(), User: "u", Password: "pw",
		ReplaceHostKey: ssh.FingerprintSHA256(other.PublicKey())})
	if res.Session != nil {
		t.Fatal("replace with the wrong fingerprint connected")
	}

	// The user explicitly replaces the key (re-flashed device).
	res, err = m.Connect(Options{Host: "127.0.0.1", Port: srv.Port(), User: "u", Password: "pw",
		ReplaceHostKey: ssh.FingerprintSHA256(srv.HostKey)})
	if err != nil || res.Session == nil {
		t.Fatalf("replace: %+v, %v", res, err)
	}
	b, _ := os.ReadFile(path)
	if strings.Count(string(b), "ssh-ed25519") != 1 {
		t.Fatalf("known_hosts should hold only the new key:\n%s", b)
	}
	// And from now on it connects without any prompt.
	res, err = m.Connect(Options{Host: "127.0.0.1", Port: srv.Port(), User: "u", Password: "pw"})
	if err != nil || res.Session == nil {
		t.Fatalf("after replace: %+v, %v", res, err)
	}
	m.Stop()
}

func TestSavedPassword(t *testing.T) {
	srv := startServer(t)
	m, _, sec := newModule(t)
	base := config.SSHProfile{Name: "box", Host: "127.0.0.1", Port: srv.Port(), User: "u", Auth: "password"}

	p, err := m.SaveProfile(base, "pw", true)
	if err != nil {
		t.Fatal(err)
	}
	if !p.HasPassword || p.ID == "" {
		t.Fatalf("profile = %+v", p)
	}
	if got, _ := sec.Get(secretKey(p.ID)); got != "pw" {
		t.Fatalf("keychain has %q", got)
	}
	if strings.Contains(mustRead(t, m), "pw\"") {
		t.Fatal("password leaked into config.json")
	}

	// Blank password + profile -> uses the saved one.
	res, err := m.Connect(Options{ProfileID: p.ID, Host: "127.0.0.1", Port: srv.Port(), User: "u",
		Auth: "password", AcceptHostKey: ssh.FingerprintSHA256(srv.HostKey)})
	if err != nil || res.Session == nil {
		t.Fatalf("connect with saved password: %+v, %v", res, err)
	}

	// Re-saving with remember and no new password keeps it.
	p, _ = m.SaveProfile(p, "", true)
	if !p.HasPassword {
		t.Fatal("saved password dropped on re-save")
	}

	// Unticking "remember" forgets it.
	p, _ = m.SaveProfile(p, "", false)
	if p.HasPassword {
		t.Fatal("HasPassword still set")
	}
	if _, err := sec.Get(secretKey(p.ID)); err != secrets.ErrNotFound {
		t.Fatal("password still in keychain")
	}
	if _, err := m.Connect(Options{ProfileID: p.ID, Host: "127.0.0.1", Port: srv.Port(), User: "u", Auth: "password"}); err == nil {
		t.Fatal("connect should fail without a saved password")
	}

	// Deleting the profile removes the secret too.
	m.SaveProfile(p, "pw", true)
	m.DeleteProfile(p.ID)
	if _, err := sec.Get(secretKey(p.ID)); err != secrets.ErrNotFound {
		t.Fatal("secret survived profile delete")
	}
	m.Stop()
}

func mustRead(t *testing.T, m *Module) string {
	t.Helper()
	b, err := readFile(filepath.Join(m.store.Dir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
