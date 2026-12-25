package cfaccess

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/nacl/box"
)

const (
	accessDomain    = ".cloudflareaccess.com"
	fedAccessDomain = ".fed.cloudflareaccess.com"
	storeURL        = "https://login.cloudflareaccess.org/transfer/"
	fedStoreURL     = "https://login.fed.cloudflareaccess.org/transfer/"
)

// login sends the user to the Access login page and waits for the token.
func (c *Client) login(ctx context.Context, host string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()

	app, err := c.appInfo(ctx, host)
	if err != nil {
		return "", err
	}
	// The public key is also the only thing that identifies this login at the
	// transfer service, so it must be new and random every time.
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	id := base64.URLEncoding.EncodeToString(pub[:])
	if err := c.OpenBrowser(loginURL(host, app.AUD, id)); err != nil {
		return "", fmt.Errorf("open the browser: %w", err)
	}
	store := storeURL
	if strings.HasSuffix(app.AuthDomain, fedAccessDomain) {
		store = fedStoreURL
	}
	sealed, senderKey, err := c.waitForToken(ctx, store+id)
	if err != nil {
		return "", err
	}
	plain, err := unseal(sealed, senderKey, priv)
	if err != nil {
		return "", err
	}
	var r struct {
		AppToken string `json:"app_token"`
	}
	if err := json.Unmarshal(plain, &r); err != nil {
		return "", errors.New("unexpected answer from the login service")
	}
	if !tokenUsable(r.AppToken, app.AUD, time.Now()) {
		return "", errors.New("the login service returned a token for another application")
	}
	return r.AppToken, nil
}

func loginURL(host, aud, id string) string {
	q := url.Values{"token": {id}, "aud": {aud}}
	back := url.URL{Scheme: "https", Host: host, RawQuery: q.Encode()}
	q.Set("redirect_url", back.String())
	q.Set("send_org_token", "true")
	q.Set("edge_token_transfer", "true")
	u := url.URL{Scheme: "https", Host: host, Path: "/cdn-cgi/access/cli", RawQuery: q.Encode()}
	return u.String()
}

// waitForToken long-polls the transfer service until the login is done.
// Network errors are retried: a phone may change networks while the user is
// in the browser.
func (c *Client) waitForToken(ctx context.Context, u string) (body, senderKey string, err error) {
	delay := c.pollDelay
	if delay == 0 {
		delay = time.Second
	}
	client := c.httpClient(time.Minute)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return "", "", err
		}
		req.Header.Set("User-Agent", clientName)
		if resp, err := client.Do(req); err == nil {
			b, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBody))
			resp.Body.Close()
			if rerr == nil && resp.StatusCode == http.StatusOK && len(b) > 0 {
				return string(b), resp.Header.Get("service-public-key"), nil
			}
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return "", "", errors.New("the login was not finished in time")
			}
			return "", "", errors.New("login cancelled")
		case <-time.After(delay):
		}
	}
}

func unseal(body, senderKey string, priv *[32]byte) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
	if err != nil || len(data) < 24 {
		return nil, errors.New("unexpected answer from the login service")
	}
	k, err := base64.URLEncoding.DecodeString(senderKey)
	if err != nil || len(k) != 32 {
		return nil, errors.New("unexpected key from the login service")
	}
	plain, ok := box.Open(nil, data[24:], (*[24]byte)(data[:24]), (*[32]byte)(k), priv)
	if !ok {
		return nil, errors.New("could not decrypt the login token")
	}
	return plain, nil
}

type appClaims struct {
	Type       string `json:"type"`
	Hostname   string `json:"hostname"`
	AuthDomain string `json:"auth_domain"`
	AUD        string `json:"aud"`
	IAT        int64  `json:"iat"`
}

// appInfo asks the edge which Access application protects host. The answer
// is signed by the team's Access domain, and checked before it is used.
func (c *Client) appInfo(ctx context.Context, host string) (appClaims, error) {
	var app appClaims
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://"+host, nil)
	if err != nil {
		return app, err
	}
	req.Header.Set("Cf-Access-Metadata-Request", "true")
	req.Header.Set("User-Agent", clientName)
	resp, err := c.httpClient(dialTimeout).Do(req)
	if err != nil {
		return app, err
	}
	resp.Body.Close()
	raw := resp.Header.Get("Cf-Access-Metadata")
	if raw == "" {
		return app, fmt.Errorf("no Access application found at %s", host)
	}
	if err := decodePart(raw, 1, &app); err != nil {
		return app, err
	}
	app.AuthDomain = strings.ToLower(app.AuthDomain)
	u, err := url.Parse("https://" + app.AuthDomain)
	if err != nil || u.Host != app.AuthDomain || u.Port() != "" || !strings.HasSuffix(app.AuthDomain, accessDomain) {
		return app, fmt.Errorf("unexpected Access login domain %q", app.AuthDomain)
	}
	if err := c.verify(ctx, raw, app.AuthDomain); err != nil {
		return app, err
	}
	iat, now := time.Unix(app.IAT, 0), time.Now()
	switch {
	case !strings.EqualFold(app.Hostname, hostOnly(host)), app.Type != "match", app.AUD == "":
		return app, errors.New("the Access application does not match this host")
	case iat.Before(now.Add(-24 * time.Hour)), iat.After(now.Add(5 * time.Minute)):
		return app, errors.New("the Access answer is out of date: check this device's clock")
	}
	return app, nil
}

// verify checks a JWT's RS256 signature with the team domain's keys.
func (c *Client) verify(ctx context.Context, jwt, domain string) error {
	var head struct{ Alg, Kid string }
	if err := decodePart(jwt, 0, &head); err != nil {
		return err
	}
	if head.Alg != "RS256" {
		return fmt.Errorf("unexpected Access signature type %q", head.Alg)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/cdn-cgi/access/certs", nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient(dialTimeout).Do(req)
	if err != nil {
		return fmt.Errorf("fetch Access keys: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch Access keys: HTTP %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct{ Kid, Kty, N, E string }
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&set); err != nil {
		return fmt.Errorf("fetch Access keys: %w", err)
	}
	dot := strings.LastIndexByte(jwt, '.')
	sig, err := base64.RawURLEncoding.DecodeString(jwt[dot+1:])
	if err != nil {
		return errors.New("malformed Access signature")
	}
	sum := sha256.Sum256([]byte(jwt[:dot]))
	for _, k := range set.Keys {
		if k.Kty != "RSA" || k.Kid != head.Kid {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig) == nil {
			return nil
		}
	}
	return errors.New("the Access answer has an invalid signature")
}

func decodePart(jwt string, i int, v any) error {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return errors.New("malformed Access token")
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[i])
	if err != nil || json.Unmarshal(b, v) != nil {
		return errors.New("malformed Access token")
	}
	return nil
}

// tokenUsable reports whether a token is unexpired and, when aud is given,
// meant for that application. The edge checks the signature.
func tokenUsable(token, aud string, now time.Time) bool {
	var c struct {
		Exp int64 `json:"exp"`
		Aud any   `json:"aud"` // a string or a list
	}
	if decodePart(token, 1, &c) != nil || now.Unix() >= c.Exp {
		return false
	}
	if aud == "" {
		return true
	}
	switch v := c.Aud.(type) {
	case string:
		return v == aud
	case []any:
		return slices.Contains(v, any(aud))
	}
	return false
}
