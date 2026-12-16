package mcp

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"ternterm/internal/config"
	"ternterm/internal/sftpfs"
	"ternterm/internal/sshterm"
	"ternterm/internal/terminal"
	"ternterm/internal/testsshd"
)

func TestCLIScriptingWorkflow(t *testing.T) {
	gate := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})

	sftpRoot := t.TempDir()
	srv, err := testsshd.Start(testsshd.Config{
		User:     "dev",
		Password: "secret",
		SFTPRoot: sftpRoot,
		Exec: func(cmd string, _ io.Reader, stdout, stderr io.Writer) int {
			switch cmd {
			case "hello":
				_, _ = io.WriteString(stdout, "line1 <ok>\nline2 > done\n")
				return 0
			case "fail":
				_, _ = io.WriteString(stderr, "err: boom\n")
				return 42
			case "bg-build":
				_, _ = io.WriteString(stdout, "compiling...\n")
				<-gate
				_, _ = io.WriteString(stdout, "built!\n")
				return 0
			default:
				_, _ = io.WriteString(stdout, "ran:"+cmd+"\n")
				return 0
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	dir := t.TempDir()
	store, err := config.OpenPath(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	sec := memSecrets{}
	terms := terminal.NewManager(noopEmit{})
	sshMod := sshterm.New(terms, store, sec)
	if err := sshMod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer sshMod.Stop()

	sftpMod := sftpfs.New(sshMod, noopEmit{})
	if err := sftpMod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer sftpMod.Stop()

	prof, err := sshMod.SaveProfile(config.SSHProfile{
		Name: "vmware",
		Host: "127.0.0.1",
		Port: srv.Port(),
		User: "dev",
		Auth: "password",
	}, "secret", true)
	if err != nil {
		t.Fatal(err)
	}
	// Trust host key once, then close so CLI exercises auto-connect.
	initRes, err := sshMod.Connect(sshterm.Options{
		ProfileID:     prof.ID,
		Name:          prof.Name,
		Host:          prof.Host,
		Port:          prof.Port,
		User:          prof.User,
		Auth:          prof.Auth,
		AcceptHostKey: ssh.FingerprintSHA256(srv.HostKey),
	})
	if err != nil || initRes.Session == nil {
		t.Fatalf("trust connect failed: %v", err)
	}
	_ = terms.Close(initRes.Session.ID)

	mod := New(Deps{
		ConfigDir: dir,
		Store:     store,
		Terms:     terms,
		SSH:       sshMod,
		SFTP:      sftpMod,
		Emit:      noopEmit{},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	mod.mu.Lock()
	mod.settings.Port = port
	mod.mu.Unlock()
	if err := saveSettings(mod.settingsPath, mod.settings); err != nil {
		t.Fatal(err)
	}
	if err := mod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer mod.Stop()

	run := func(stdin string, args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		code := RunCLI(dir, args, strings.NewReader(stdin), &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	// 1. exec by profile name: raw stdout, no wrapper, exit 0.
	code, out, errOut := run("", "exec", "vmware", "hello")
	if code != 0 || errOut != "" || out != "line1 <ok>\nline2 > done\n" {
		t.Fatalf("exec hello: code=%d out=%q err=%q", code, out, errOut)
	}

	// 2. exec non-zero exit code + stderr.
	code, out, errOut = run("", "exec", "vmware", "fail")
	if code != 42 || out != "" || errOut != "err: boom\n" {
		t.Fatalf("exec fail: code=%d out=%q err=%q", code, out, errOut)
	}

	// 3. upload -> read -> download round-trip.
	localSrc := filepath.Join(t.TempDir(), "payload.txt")
	if err := os.WriteFile(localSrc, []byte("hello <cli>!\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = run("", "upload", "vmware", localSrc, "payload.txt")
	if code != 0 {
		t.Fatalf("upload failed: code=%d err=%q", code, errOut)
	}
	code, out, errOut = run("", "read", "vmware", "payload.txt")
	if code != 0 || out != "hello <cli>!\n" {
		t.Fatalf("read failed: code=%d out=%q err=%q", code, out, errOut)
	}
	dlDir := t.TempDir()
	code, _, errOut = run("", "download", "vmware", "payload.txt", dlDir)
	if code != 0 {
		t.Fatalf("download failed: code=%d err=%q", code, errOut)
	}
	gotBytes, err := os.ReadFile(filepath.Join(dlDir, "payload.txt"))
	if err != nil || string(gotBytes) != "hello <cli>!\n" {
		t.Fatalf("downloaded file mismatch: %q err=%v", string(gotBytes), err)
	}

	// 4. write from stdin -> read back.
	code, _, errOut = run("from-stdin\n", "write", "vmware", "stdin.txt")
	if code != 0 {
		t.Fatalf("write failed: code=%d err=%q", code, errOut)
	}
	code, out, _ = run("", "read", "vmware", "stdin.txt")
	if code != 0 || out != "from-stdin\n" {
		t.Fatalf("read stdin.txt: code=%d out=%q", code, out)
	}

	// 5. Background exec -> job read mid-run -> job wait.
	code, out, errOut = run("", "exec", "-b", "vmware", "bg-build")
	if code != 0 {
		t.Fatalf("exec -b failed: code=%d err=%q", code, errOut)
	}
	jobID := strings.TrimSpace(out)
	if !strings.HasPrefix(jobID, "job") {
		t.Fatalf("expected jobId, got %q", out)
	}
	code, out, errOut = run("", "job", "read", jobID, "--wait", "2000")
	if code != 0 || !strings.Contains(out, "compiling...") || !strings.Contains(out, "status: running") {
		t.Fatalf("job read mid-run: code=%d out=%q err=%q", code, out, errOut)
	}
	close(gate)
	code, out, errOut = run("", "job", "wait", jobID, "--timeout", "3000")
	if code != 0 || !strings.Contains(out, "built!") {
		t.Fatalf("job wait: code=%d out=%q err=%q", code, out, errOut)
	}

	// 6. discover profiles works.
	code, out, errOut = run("", "discover", "profiles")
	if code != 0 || !strings.Contains(out, "vmware") {
		t.Fatalf("discover profiles: code=%d out=%q err=%q", code, out, errOut)
	}
}
