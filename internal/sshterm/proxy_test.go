package sshterm

import (
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"testing"
)

func TestSplitCommandLineAndExpand(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{
			in:   `cloudflared access ssh --hostname %h`,
			want: []string{"cloudflared", "access", "ssh", "--hostname", "%h"},
		},
		{
			in:   `"C:\Program Files (x86)\cloudflared\cloudflared.exe" access ssh --hostname %h`,
			want: []string{`C:\Program Files (x86)\cloudflared\cloudflared.exe`, "access", "ssh", "--hostname", "%h"},
		},
		{
			in:   `ssh -W '%h:%p' jumpbox`,
			want: []string{"ssh", "-W", "%h:%p", "jumpbox"},
		},
	}
	for _, tc := range cases {
		got, err := splitCommandLine(tc.in)
		if err != nil {
			t.Fatalf("splitCommandLine(%q) error = %v", tc.in, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("splitCommandLine(%q) = %#v, want %#v", tc.in, got, tc.want)
		}
	}
	if _, err := splitCommandLine(`"unclosed`); err == nil {
		t.Fatal("expected error for unclosed quote")
	}
	if got := expandProxyArg("%h:%p/%%", "ssh.5splay.com", 2222); got != "ssh.5splay.com:2222/%" {
		t.Fatalf("expandProxyArg = %q", got)
	}
}

// TestHelperTCPProxy is invoked as a subprocess by TestConnectViaProxyCommand
// to act like `cloudflared access ssh` / `nc %h %p` without external tools.
func TestHelperTCPProxy(t *testing.T) {
	if os.Getenv("FREEXTERN_HELPER_PROXY") != "1" {
		return
	}
	var host, port string
	for i, a := range os.Args {
		if a == "--" && i+2 < len(os.Args) {
			host, port = os.Args[i+1], os.Args[i+2]
			break
		}
	}
	conn, err := net.Dial("tcp", net.JoinHostPort(host, port))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	defer conn.Close()
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	_, _ = io.Copy(os.Stdout, conn)
	os.Exit(0)
}

func TestConnectViaProxyCommand(t *testing.T) {
	srv := startServer(t)
	m, _, _ := newModule(t)
	t.Setenv("FREEXTERN_HELPER_PROXY", "1")

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pc := fmt.Sprintf(`"%s" -test.run=^TestHelperTCPProxy$ -- %%h %%p`, exe)
	opts := Options{
		Name:         "CF Tunnel",
		Host:         "127.0.0.1",
		Port:         srv.Port(),
		User:         "u",
		Auth:         "password",
		Password:     "pw",
		ProxyCommand: pc,
	}

	// 1st connect: unknown host key prompt.
	res, err := m.Connect(opts)
	if err != nil {
		t.Fatalf("1st connect: %v", err)
	}
	if res.HostKey == nil {
		t.Fatal("expected host key prompt")
	}

	// 2nd connect: accept host key -> establishes SSH session over ProxyCommand.
	opts.AcceptHostKey = res.HostKey.Fingerprint
	res, err = m.Connect(opts)
	if err != nil {
		t.Fatalf("2nd connect: %v", err)
	}
	if res.Session == nil {
		t.Fatal("expected session")
	}
	if res.Session.Title != "CF Tunnel" {
		t.Fatalf("session title = %q, want %q", res.Session.Title, "CF Tunnel")
	}
	m.terms.Close(res.Session.ID)
}
