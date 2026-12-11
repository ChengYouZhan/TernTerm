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
