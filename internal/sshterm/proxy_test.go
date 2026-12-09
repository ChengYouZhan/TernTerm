package sshterm

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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

// Regression: from the macOS Dock the app's PATH is /usr/bin:/bin:/usr/sbin:/sbin,
// so a bare "cloudflared" installed by Homebrew was reported as "not found in
// PATH". A bare proxy executable must also be found in the usual install
// folders ($HOME/.local/bin is one of them, and easy to fake in a test).
func TestProxyCommandFoundOutsidePATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install-folder fallback is Unix-only")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_, _ = c.Write([]byte("hello"))
			c.Close()
		}
	}()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// The test binary, under a bare name, stands in for cloudflared.
	if err := os.Symlink(exe, filepath.Join(bin, "fake-cloudflared")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir()) // like the Dock: the tool is not on PATH
	t.Setenv("FREEXTERN_HELPER_PROXY", "1")

	port := ln.Addr().(*net.TCPAddr).Port
	pc, err := dialProxyCommand(context.Background(),
		`fake-cloudflared -test.run=^TestHelperTCPProxy$ -- %h %p`, "127.0.0.1", port)
	if err != nil {
		t.Fatalf("dialProxyCommand: %v", err)
	}
	defer pc.Close()
	got, err := io.ReadAll(pc)
	if err != nil {
		t.Fatalf("read through proxy: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("read %q through proxy, want %q (stderr: %s)", got, "hello", pc.Stderr())
	}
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
