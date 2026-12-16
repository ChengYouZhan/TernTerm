package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"ternterm/internal/config"
	"ternterm/internal/sshterm"
	"ternterm/internal/terminal"
	"ternterm/internal/testsshd"
)

func TestBackgroundExecMidRunReadWaitListAndKill(t *testing.T) {
	gate := make(chan struct{})
	hangGate := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
		select {
		case <-hangGate:
		default:
			close(hangGate)
		}
	})

	srv, err := testsshd.Start(testsshd.Config{
		User:     "dev",
		Password: "secret",
		Exec: func(cmd string, _ io.Reader, stdout, stderr io.Writer) int {
			switch cmd {
			case "stream":
				_, _ = io.WriteString(stdout, "step-1\n")
				<-gate
				_, _ = io.WriteString(stdout, "step-2\n")
				_, _ = io.WriteString(stderr, "warn-1\n")
				return 0
			case "hang":
				_, _ = io.WriteString(stdout, "started\n")
				<-hangGate
				return 0
			default:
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

	prof, err := sshMod.SaveProfile(config.SSHProfile{
		Name: "builder",
		Host: "127.0.0.1",
		Port: srv.Port(),
		User: "dev",
		Auth: "password",
	}, "secret", true)
	if err != nil {
		t.Fatal(err)
	}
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
		t.Fatalf("connect failed: %v", err)
	}

	mod := New(Deps{
		ConfigDir: dir,
		Store:     store,
		Terms:     terms,
		SSH:       sshMod,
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

	callJSON := func(name string, args map[string]any) map[string]any {
		t.Helper()
		resp := rpcCall(t, url, st.Token, "tools/call", map[string]any{"name": name, "arguments": args})
		resMap := resp.Result.(map[string]any)
		if resMap["isError"] == true {
			t.Fatalf("%s(%+v) returned error: %+v", name, args, resMap)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(resMap["content"].([]any)[0].(map[string]any)["text"].(string)), &out); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
		return out
	}

	// 1. Start a background job targeting the profile name.
	started := callJSON("exec", map[string]any{
		"target":     "builder",
		"command":    "stream",
		"background": true,
	})
	jobID := started["jobId"].(string)
	if jobID == "" || started["status"] != "running" {
		t.Fatalf("unexpected start response: %+v", started)
	}

	// 2. Read output mid-run (with timeoutMs waiting for first chunk).
	mid := callJSON("exec_job", map[string]any{
		"action":    "read",
		"jobId":     jobID,
		"timeoutMs": 2000,
	})
	if mid["status"] != "running" || !strings.Contains(mid["stdout"].(string), "step-1") {
		t.Fatalf("expected mid-run step-1 while running, got: %+v", mid)
	}
	nextOff := int(mid["nextStdoutOffset"].(float64))

	// 3. List jobs includes the running job.
	listed := callJSON("exec_job", map[string]any{"action": "list"})
	jobs := listed["jobs"].([]any)
	if len(jobs) != 1 {
		t.Fatalf("expected 1 job in list, got %+v", listed)
	}

	// 4. Release the gate and wait for completion from nextOff.
	close(gate)
	done := callJSON("exec_job", map[string]any{
		"action":       "wait",
		"jobId":        jobID,
		"stdoutOffset": nextOff,
		"timeoutMs":    3000,
	})
	if done["status"] != "done" || done["exitCode"].(float64) != 0 {
		t.Fatalf("expected done exit 0, got: %+v", done)
	}
	if strings.Contains(done["stdout"].(string), "step-1") || !strings.Contains(done["stdout"].(string), "step-2") {
		t.Fatalf("expected incremental stdout with only step-2, got: %q", done["stdout"])
	}
	if !strings.Contains(done["stderr"].(string), "warn-1") {
		t.Fatalf("expected stderr warn-1, got: %q", done["stderr"])
	}

	// 5. Start a hanging job and kill it.
	hung := callJSON("exec", map[string]any{
		"target":     "builder",
		"command":    "hang",
		"background": true,
	})
	hangID := hung["jobId"].(string)
	_ = callJSON("exec_job", map[string]any{
		"action":    "read",
		"jobId":     hangID,
		"timeoutMs": 2000,
	})
	killed := callJSON("exec_job", map[string]any{
		"action": "kill",
		"jobId":  hangID,
	})
	if killed["status"] != "killed" {
		t.Fatalf("expected killed status, got: %+v", killed)
	}
	close(hangGate)

	// 6. Policy checks for exec_job.
	if isMutatingTool("exec_job", map[string]any{"action": "list"}) {
		t.Error("exec_job(list) should not be mutating")
	}
	if isMutatingTool("exec_job", map[string]any{"action": "read"}) {
		t.Error("exec_job(read) should not be mutating")
	}
	if isMutatingTool("exec_job", map[string]any{"action": "wait"}) {
		t.Error("exec_job(wait) should not be mutating")
	}
	if !isMutatingTool("exec_job", map[string]any{"action": "kill"}) {
		t.Error("exec_job(kill) should be mutating")
	}
}
