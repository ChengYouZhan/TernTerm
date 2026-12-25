// Package cfaccess connects to a server behind Cloudflare Access without the
// cloudflared program, for platforms where Ternterm can't run one (Android).
//
// It speaks the same protocol as `cloudflared access ssh`: the stream is
// carried in WebSocket binary frames to https://<hostname>, authorized by an
// Access token. When there is no valid token the user logs in with their own
// browser, and the token comes back end-to-end encrypted (NaCl box) through
// Cloudflare's transfer service. The protocol was written from cloudflared's
// source (Apache-2.0, https://github.com/cloudflare/cloudflared).
package cfaccess

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const (
	tokenHeader   = "Cf-Access-Token"
	loginPath     = "/cdn-cgi/access/login"
	loginTimeout  = 10 * time.Minute
	dialTimeout   = 20 * time.Second
	maxBody       = 1 << 20
	clientName    = "ternterm"
	secretsPrefix = "cfaccess:"
)

// TokenStore keeps Access tokens (a secrets.Store).
type TokenStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

// Client opens connections through Cloudflare Access.
type Client struct {
	Tokens TokenStore
	// OpenBrowser shows the login page. Dial then waits for the login to
	// finish, or for its context to be cancelled.
	OpenBrowser func(url string) error

	// Test seams: both are nil in the app.
	dialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	tlsConfig   *tls.Config
	pollDelay   time.Duration
}

// errNeedLogin means Access answered instead of the server behind it.
var errNeedLogin = errors.New("cloudflare access login required")

// Dial connects to the SSH server published at hostname, asking the user to
// log in first when needed.
func (c *Client) Dial(ctx context.Context, hostname string) (net.Conn, error) {
	host, err := cleanHost(hostname)
	if err != nil {
		return nil, err
	}
	key := secretsPrefix + host
	token, _ := c.Tokens.Get(key)
	if token != "" && !tokenUsable(token, "", time.Now()) {
		token = ""
	}
	conn, err := c.connect(ctx, host, token)
	if !errors.Is(err, errNeedLogin) {
		return conn, err
	}
	// No token, or one that was revoked: log in and try once more.
	_ = c.Tokens.Delete(key)
	token, err = c.login(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("cloudflare access: %w", err)
	}
	conn, err = c.connect(ctx, host, token)
	if errors.Is(err, errNeedLogin) {
		return nil, errors.New("cloudflare access: this account is not allowed to use " + host)
	}
	if err != nil {
		return nil, err
	}
	// Failing to save only means logging in again next time.
	_ = c.Tokens.Set(key, token)
	return conn, nil
}

// cleanHost accepts only a bare host name (optionally with a port), so a
// profile can't smuggle a path or user info into the login URL.
func cleanHost(h string) (string, error) {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimSuffix(strings.TrimPrefix(h, "https://"), "/")
	u, err := url.Parse("https://" + h)
	if err != nil || h == "" || u.Host != h || u.Hostname() == "" {
		return "", fmt.Errorf("invalid Cloudflare Access hostname %q", h)
	}
	return h, nil
}

func (c *Client) connect(ctx context.Context, host, token string) (net.Conn, error) {
	d := websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		NetDialContext:   c.dialContext,
		TLSClientConfig:  c.tlsConfig,
		HandshakeTimeout: dialTimeout,
	}
	h := http.Header{"User-Agent": {clientName}}
	if token != "" {
		h.Set(tokenHeader, token)
	}
	ws, resp, err := d.DialContext(ctx, "wss://"+host, h)
	if err == nil {
		return &wsConn{ws: ws, remote: wsAddr(net.JoinHostPort(hostOnly(host), "22"))}, nil
	}
	if resp == nil {
		return nil, fmt.Errorf("connect to %s: %w", host, err)
	}
	if isLoginRedirect(resp) {
		return nil, errNeedLogin
	}
	return nil, fmt.Errorf("connect to %s: %w (HTTP %d)", host, err, resp.StatusCode)
}

func hostOnly(h string) string {
	if n, _, err := net.SplitHostPort(h); err == nil {
		return n
	}
	return h
}

func isLoginRedirect(resp *http.Response) bool {
	if resp.StatusCode != http.StatusFound {
		return false
	}
	loc, err := resp.Location()
	return err == nil && strings.HasPrefix(loc.Path, loginPath)
}

// httpClient never follows redirects: a redirect is an answer here.
func (c *Client) httpClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:             http.ProxyFromEnvironment,
			DialContext:       c.dialContext,
			TLSClientConfig:   c.tlsConfig,
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
