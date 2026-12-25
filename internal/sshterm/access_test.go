package sshterm

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"ternterm/internal/config"
	"ternterm/internal/testsshd"
)

func TestAccessHostname(t *testing.T) {
	for cmd, want := range map[string]string{
		"cloudflared access ssh --hostname %h":                                               "h.example.com",
		"cloudflared access tcp --hostname=ssh.b.c":                                          "ssh.b.c",
		`"C:\Program Files (x86)\cloudflared\cloudflared.exe" access ssh -T %h`:              "h.example.com",
		"/opt/homebrew/bin/cloudflared access ssh --hostname %h":                             "h.example.com",
		"cloudflared access ssh":                                                             "",
		"cloudflared access ssh --hostname":                                                  "",
		"cloudflared access ssh --hostname %h --service-token-id x --service-token-secret y": "",
		"nc %h %p":           "",
		"ssh -W %h:%p jump":  "",
		"cloudflared tunnel": "",
	} {
		got, err := accessHostname(cmd, "h.example.com", 22)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("accessHostname(%q) = %q, %v; want %q", cmd, got, err, want)
		}
	}
}

func TestConnectUsesAccessDialerInsteadOfRunningAProgram(t *testing.T) {
	srv := startServer(t)
	m, _, _ := newModule(t)
	dialed := ""
	m.SetAccessDialer(func(_ context.Context, name string) (net.Conn, error) {
		dialed = name
		return net.Dial("tcp", srv.Addr())
	})
	o := Options{Host: "ssh.example.com", User: "u", Password: "pw", ProxyCommand: "cloudflared access ssh --hostname %h"}
	res, err := m.Connect(o)
	if err != nil || res.HostKey == nil {
		t.Fatalf("connect: %+v, %v", res, err)
	}
	o.AcceptHostKey = res.HostKey.Fingerprint
	if res, err = m.Connect(o); err != nil || res.Session == nil {
		t.Fatalf("connect after accept: %+v, %v", res, err)
	}
	if dialed != "ssh.example.com" {
		t.Errorf("dialed %q", dialed)
	}
	o.ProxyCommand = "nc %h %p"
	if _, err := m.Connect(o); err == nil || !strings.Contains(err.Error(), "can't run a ProxyCommand") {
		t.Errorf("other proxy command: %v", err)
	}
}

func TestStoredKeys(t *testing.T) {
	m, _, sec := newModule(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("open"))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := m.ImportKey(pem.EncodeToMemory(block))
	if err != nil || !strings.HasPrefix(ref, StoredKeyPrefix) {
		t.Fatalf("ImportKey = %q, %v", ref, err)
	}
	o := Options{Auth: "key", KeyPath: ref}
	if _, err := m.authMethods(o); err == nil || !strings.Contains(err.Error(), "enter its passphrase") {
		t.Errorf("without passphrase: %v", err)
	}
	o.Passphrase = "open"
	if _, err := m.authMethods(o); err != nil {
		t.Errorf("with passphrase: %v", err)
	}
	pub, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		t.Fatal(err)
	}
	srv, err := testsshd.Start(testsshd.Config{User: "u", AuthorizedKey: pub, Password: "unused"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	o.Host, o.Port, o.User, o.AcceptHostKey = "127.0.0.1", srv.Port(), "u", ssh.FingerprintSHA256(srv.HostKey)
	if res, err := m.Connect(o); err != nil || res.Session == nil {
		t.Errorf("log in with the stored key: %+v, %v", res, err)
	}
	if _, err := m.ImportKey([]byte("ssh-ed25519 AAAA public")); err == nil {
		t.Error("a public key was accepted")
	}

	// A key shared by two profiles stays until both are gone.
	name := strings.TrimPrefix(ref, StoredKeyPrefix)
	p, _ := m.store.SaveSSHProfile(config.SSHProfile{Host: "a", Auth: "key", KeyPath: ref})
	if err := m.ForgetUnusedKey(ref); err != nil {
		t.Fatal(err)
	}
	if _, err := sec.Get(name); err != nil {
		t.Errorf("a key in use was deleted: %v", err)
	}
	m.store.DeleteSSHProfile(p.ID)
	m.ForgetUnusedKey(ref)
	if _, err := sec.Get(name); err == nil {
		t.Error("an unused key was kept")
	}
}
