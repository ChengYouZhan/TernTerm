package sshterm

import (
	"context"
	"errors"
	"net"
	"path"
	"strings"
)

// AccessDialer opens a connection through Cloudflare Access.
type AccessDialer func(ctx context.Context, hostname string) (net.Conn, error)

// SetAccessDialer is for platforms that can't run a ProxyCommand (Android):
// `cloudflared access ssh` commands then use d, and any other command is
// refused. Call it before Start.
func (m *Module) SetAccessDialer(d AccessDialer) { m.access = d }

var errNoProxyCommand = errors.New("this device can't run a ProxyCommand: only \"cloudflared access ssh --hostname …\" is supported")

// accessHostname returns the hostname of a `cloudflared access ssh` command.
// Options it doesn't know (such as service tokens) are refused rather than
// silently ignored.
func accessHostname(tmpl, host string, port int) (string, error) {
	args, err := splitCommandLine(tmpl)
	if err != nil {
		return "", err
	}
	exe := path.Base(strings.ReplaceAll(args[0], `\`, "/"))
	exe = strings.TrimSuffix(strings.ToLower(exe), ".exe")
	if exe != "cloudflared" || len(args) < 3 || (args[1] != "access" && args[1] != "forward") ||
		(args[2] != "ssh" && args[2] != "tcp") {
		return "", errNoProxyCommand
	}
	name := ""
	for rest := args[3:]; len(rest) > 0; rest = rest[1:] {
		flag, val, hasVal := strings.Cut(strings.TrimLeft(rest[0], "-"), "=")
		if !strings.HasPrefix(rest[0], "-") || (flag != "hostname" && flag != "tunnel-host" && flag != "T") {
			return "", errNoProxyCommand
		}
		if !hasVal {
			if len(rest) < 2 {
				return "", errNoProxyCommand
			}
			rest = rest[1:]
			val = rest[0]
		}
		name = expandProxyArg(val, host, port)
	}
	if name == "" {
		return "", errNoProxyCommand
	}
	return name, nil
}
