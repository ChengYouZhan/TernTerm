package sshterm

import (
	"strings"
	"testing"
)

func TestParseSSHConfig(t *testing.T) {
	const raw = `
# Global defaults (skipped)
Host *
    ServerAliveInterval 60

Host prod-api
    HostName 10.0.1.50
    User deploy
    Port 2222
    IdentityFile ~/.ssh/id_ed25519

Host pi-tunnel
    HostName pi.example.com
    User pi
    ProxyCommand cloudflared access ssh --hostname %h

Host db-internal
    HostName 10.0.2.10
    User admin
    ProxyJump bastion.example.com
`
	got := ParseSSHConfig(strings.NewReader(raw))
	if len(got) != 3 {
		t.Fatalf("got %d profiles, want 3: %+v", len(got), got)
	}
	if got[0].Name != "prod-api" || got[0].Host != "10.0.1.50" || got[0].Port != 2222 || got[0].User != "deploy" || got[0].Auth != "key" || !strings.HasSuffix(got[0].KeyPath, "id_ed25519") {
		t.Errorf("prod-api = %+v", got[0])
	}
	if got[1].ProxyCommand != "cloudflared access ssh --hostname %h" {
		t.Errorf("pi-tunnel ProxyCommand = %q", got[1].ProxyCommand)
	}
	if got[2].ProxyCommand != "ssh -W %h:%p bastion.example.com" {
		t.Errorf("db-internal ProxyCommand = %q", got[2].ProxyCommand)
	}
}

// Every alias on one Host line shares the options below it, not just the last.
func TestParseSSHConfigMultipleAliases(t *testing.T) {
	const raw = `
Host a b c
    HostName 10.0.0.1
    User root
    Port 2200
`
	got := ParseSSHConfig(strings.NewReader(raw))
	if len(got) != 3 {
		t.Fatalf("got %d profiles, want 3: %+v", len(got), got)
	}
	for i, name := range []string{"a", "b", "c"} {
		p := got[i]
		if p.Name != name || p.Host != "10.0.0.1" || p.User != "root" || p.Port != 2200 {
			t.Errorf("profile %d = %+v, want %s -> root@10.0.0.1:2200", i, p, name)
		}
	}
}
