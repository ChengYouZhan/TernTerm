package mcp

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"ternterm/internal/config"
	"ternterm/internal/secrets"
	"ternterm/internal/sftpfs"
	"ternterm/internal/sshterm"
	"ternterm/internal/terminal"
	"ternterm/internal/testsshd"
)

type memSecrets map[string]string

func (m memSecrets) Get(key string) (string, error) {
	v, ok := m[key]
	if !ok {
		return "", secrets.ErrNotFound
	}
	return v, nil
}
func (m memSecrets) Set(key, value string) error { m[key] = value; return nil }
func (m memSecrets) Delete(key string) error     { delete(m, key); return nil }

func TestProfileTargetAutoConnectReuseAndReconnect(t *testing.T) {
	root := t.TempDir()
	srv, err := testsshd.Start(testsshd.Config{
		User:     "dev",
		Password: "secret",
		SFTPRoot: root,
		Exec: func(cmd string, _ io.Reader, stdout, _ io.Writer) int {
			_, _ = io.WriteString(stdout, "ok:"+cmd+"\n")
			return 0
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

	// Save a profile named "vmware" and pre-trust the test host key.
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
	// Trust host key once, then close the initial session so auto-connect is exercised.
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
		t.Fatalf("trust connect failed: res=%+v err=%v", initRes, err)
	}
	if err := terms.Close(initRes.Session.ID); err != nil {
		t.Fatal(err)
	}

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
	if err := mod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer mod.Stop()
	st := mod.Status()
	url := "http://" + st.ListenAddr + "/mcp"

	countSSHSessions := func() int {
		n := 0
		for _, s := range mod.safeSessions() {
			if s.Kind == "ssh" {
				n++
			}
		}
		return n
	}

	if got := countSSHSessions(); got != 0 {
		t.Fatalf("expected 0 open SSH sessions before auto-connect, got %d", got)
	}

	targetRe := regexp.MustCompile(`target=(\S+)`)
	// 1. exec by profile name auto-connects.
	resp := rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "vmware", "command": "uname"},
	})
	resMap := resp.Result.(map[string]any)
	if resMap["isError"] == true {
		t.Fatalf("exec(vmware) failed: %+v", resMap)
	}
	text := resMap["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "ok:uname") {
		t.Fatalf("unexpected stdout: %q", text)
	}
	m := targetRe.FindStringSubmatch(text)
	if len(m) < 2 {
		t.Fatalf("missing target in exec output: %q", text)
	}
	firstSID := m[1]
	if got := countSSHSessions(); got != 1 {
		t.Fatalf("expected 1 open SSH session after auto-connect, got %d", got)
	}

	// 2. Second exec (case-insensitive profile name) reuses the same session.
	resp = rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "VMWARE", "command": "id"},
	})
	resMap = resp.Result.(map[string]any)
	if resMap["isError"] == true {
		t.Fatalf("exec(VMWARE) failed: %+v", resMap)
	}
	text = resMap["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "target="+firstSID) || !strings.Contains(text, "ok:id") {
		t.Fatalf("expected reuse of %s, got %q", firstSID, text)
	}
	if got := countSSHSessions(); got != 1 {
		t.Fatalf("expected still 1 SSH session after reuse, got %d", got)
	}

	// 3. fs_op by profile name reuses the same session.
	resp = rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "fs_op",
		"arguments": map[string]any{"fsId": "vmware", "action": "list", "path": "/"},
	})
	if resp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("fs_op(vmware) failed: %+v", resp.Result)
	}

	// 4. close_session by profile name closes the session.
	resp = rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "close_session",
		"arguments": map[string]any{"sessionId": "vmware"},
	})
	if resp.Result.(map[string]any)["isError"] == true {
		t.Fatalf("close_session(vmware) failed: %+v", resp.Result)
	}
	if got := countSSHSessions(); got != 0 {
		t.Fatalf("expected 0 SSH sessions after close_session, got %d", got)
	}

	// 5. close_session when not connected returns error instead of auto-connecting.
	resp = rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "close_session",
		"arguments": map[string]any{"sessionId": "vmware"},
	})
	if resp.Result.(map[string]any)["isError"] != true {
		t.Fatalf("expected close_session on disconnected profile to error, got %+v", resp.Result)
	}
	if got := countSSHSessions(); got != 0 {
		t.Fatalf("close_session must not auto-connect, got %d sessions", got)
	}

	// 6. Calling exec again after disconnect auto-connects a new session.
	resp = rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "vmware", "command": "reconnected"},
	})
	resMap = resp.Result.(map[string]any)
	if resMap["isError"] == true {
		t.Fatalf("exec after reconnect failed: %+v", resMap)
	}
	text = resMap["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "ok:reconnected") || strings.Contains(text, "target="+firstSID) {
		t.Fatalf("expected new session after reconnect, got %q (first=%s)", text, firstSID)
	}

	// 7. Ambiguous profile names return a clear error.
	_, err = store.SaveSSHProfile(config.SSHProfile{Name: "dup", Host: "127.0.0.1", Port: srv.Port(), User: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.SaveSSHProfile(config.SSHProfile{Name: "dup", Host: "127.0.0.1", Port: srv.Port(), User: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	resp = rpcCall(t, url, st.Token, "tools/call", map[string]any{
		"name":      "exec",
		"arguments": map[string]any{"target": "dup", "command": "echo hi"},
	})
	resMap = resp.Result.(map[string]any)
	if resMap["isError"] != true || !strings.Contains(resMap["content"].([]any)[0].(map[string]any)["text"].(string), "ambiguous") {
		t.Fatalf("expected ambiguous error, got %+v", resMap)
	}
}
