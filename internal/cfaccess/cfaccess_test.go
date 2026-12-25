package cfaccess

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/nacl/box"

	"ternterm/internal/secrets"
)

const (
	appHost = "ssh.example.com"
	team    = "team.cloudflareaccess.com"
)

// edge fakes Cloudflare: the protected host, the team domain and the token
// transfer service, all on one TLS server that every host name dials to.
type edge struct {
	t       *testing.T
	key     *rsa.PrivateKey
	signKey *rsa.PrivateKey // signs the metadata; differs from key to fake a forgery
	domain  string
	aud     string // audience of the issued token
	srv     *httptest.Server

	mu     sync.Mutex
	valid  string // the token the edge accepts
	stored map[string][2]string
	logins int
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func jwt(t *testing.T, k *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	body, _ := json.Marshal(claims)
	s := b64([]byte(`{"alg":"RS256","kid":"k1"}`)) + "." + b64(body)
	sum := sha256.Sum256([]byte(s))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return s + "." + b64(sig)
}

func newEdge(t *testing.T) *edge {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	e := &edge{t: t, key: k, signKey: k, domain: team, aud: "aud1", stored: map[string][2]string{}}
	e.srv = httptest.NewTLSServer(http.HandlerFunc(e.serve))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *edge) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Host == team && r.URL.Path == "/cdn-cgi/access/certs":
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": "k1", "kty": "RSA", "n": b64(e.key.N.Bytes()), "e": b64(big.NewInt(int64(e.key.E)).Bytes()),
		}}})
	case r.Host == "login.cloudflareaccess.org":
		e.mu.Lock()
		v, ok := e.stored[strings.TrimPrefix(r.URL.Path, "/transfer/")]
		e.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("service-public-key", v[1])
		io.WriteString(w, v[0])
	case r.Host == appHost && r.Method == http.MethodHead:
		w.Header().Set("Cf-Access-Metadata", jwt(e.t, e.signKey, map[string]any{
			"type": "match", "hostname": appHost, "auth_domain": e.domain, "aud": "aud1", "iat": time.Now().Unix(),
		}))
	case r.Host == appHost:
		e.mu.Lock()
		ok := e.valid != "" && r.Header.Get(tokenHeader) == e.valid
		e.mu.Unlock()
		if !ok {
			http.Redirect(w, r, "https://"+team+loginPath+"/"+appHost, http.StatusFound)
			return
		}
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			_, b, err := ws.ReadMessage()
			if err != nil {
				return
			}
			ws.WriteMessage(websocket.BinaryMessage, b)
		}
	default:
		http.Error(w, "unexpected "+r.Host+r.URL.Path, http.StatusTeapot)
	}
}

// login plays the user finishing the login in the browser.
func (e *edge) login(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Host != appHost || u.Path != "/cdn-cgi/access/cli" || u.Query().Get("aud") != "aud1" {
		e.t.Errorf("login URL = %s", raw)
	}
	id := u.Query().Get("token")
	pk, err := base64.URLEncoding.DecodeString(id)
	if err != nil || len(pk) != 32 {
		e.t.Fatalf("bad public key in %s", raw)
	}
	tok := jwt(e.t, e.key, map[string]any{"aud": []string{e.aud}, "exp": time.Now().Add(time.Hour).Unix()})
	msg, _ := json.Marshal(map[string]string{"app_token": tok, "org_token": "org"})
	pub, priv, _ := box.GenerateKey(rand.Reader)
	var nonce [24]byte
	rand.Read(nonce[:])
	sealed := box.Seal(nonce[:], msg, &nonce, (*[32]byte)(pk), priv)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logins++
	e.valid = tok
	e.stored[id] = [2]string{base64.StdEncoding.EncodeToString(sealed), base64.URLEncoding.EncodeToString(pub[:])}
	return nil
}

func (e *edge) client() *Client {
	return &Client{
		Tokens:      &secrets.Memory{},
		OpenBrowser: e.login,
		tlsConfig:   &tls.Config{InsecureSkipVerify: true}, // test server certificate
		pollDelay:   5 * time.Millisecond,
		dialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, e.srv.Listener.Addr().String())
		},
	}
}

func echo(t *testing.T, c net.Conn) {
	t.Helper()
	defer c.Close()
	msg := strings.Repeat("0123456789", 1000)
	go c.Write([]byte(msg))
	// Small reads: one frame must survive being read in pieces.
	got := make([]byte, 0, len(msg))
	buf := make([]byte, 7)
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for len(got) < len(msg) {
		n, err := c.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, buf[:n]...)
	}
	if string(got) != msg {
		t.Error("stream was garbled")
	}
}

func TestDialLogsInOnceThenReusesTheToken(t *testing.T) {
	e := newEdge(t)
	c := e.client()
	for range 2 {
		conn, err := c.Dial(context.Background(), appHost)
		if err != nil {
			t.Fatal(err)
		}
		echo(t, conn)
	}
	if e.logins != 1 {
		t.Errorf("logins = %d, want 1", e.logins)
	}
	// A revoked token leads to a new login, not an error.
	e.mu.Lock()
	e.valid = ""
	e.mu.Unlock()
	conn, err := c.Dial(context.Background(), appHost)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if e.logins != 2 {
		t.Errorf("logins after revoke = %d, want 2", e.logins)
	}
}

func TestDialRefusesForgedApplicationInfo(t *testing.T) {
	forged, _ := rsa.GenerateKey(rand.Reader, 2048)
	for name, change := range map[string]func(*edge){
		"signature": func(e *edge) { e.signKey = forged },
		"domain":    func(e *edge) { e.domain = "evil.example.com" },
		"path":      func(e *edge) { e.domain = "evil.example.com/x.cloudflareaccess.com" },
	} {
		e := newEdge(t)
		change(e)
		if _, err := e.client().Dial(context.Background(), appHost); err == nil {
			t.Errorf("%s: want an error", name)
		}
		if e.logins != 0 {
			t.Errorf("%s: the browser was opened", name)
		}
	}
}

func TestDialRefusesTokenForAnotherApplication(t *testing.T) {
	e := newEdge(t)
	e.aud = "other"
	if _, err := e.client().Dial(context.Background(), appHost); err == nil {
		t.Fatal("want an error")
	}
}

func TestLoginCanBeCancelled(t *testing.T) {
	e := newEdge(t)
	c := e.client()
	ctx, cancel := context.WithCancel(context.Background())
	c.OpenBrowser = func(string) error { cancel(); return nil }
	_, err := c.Dial(ctx, appHost)
	if err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("err = %v", err)
	}
}

func TestCleanHost(t *testing.T) {
	for in, want := range map[string]string{
		"SSH.example.com": "ssh.example.com", "https://a.b/": "a.b", "a.b:8443": "a.b:8443",
		"": "", "a.b/path": "", "user@a.b": "", "a.b?x=1": "",
	} {
		got, err := cleanHost(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("cleanHost(%q) = %q, %v", in, got, err)
		}
	}
}
