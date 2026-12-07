package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/pkg/client"
)

// guardDaemon is a daemon whose HTTP transport is built by the test, so
// each test can pick the http/auth configuration and the logger.
type guardDaemon struct {
	Srv *Server
	Cfg *config.Config
	Dir string
}

func newGuardDaemon(t *testing.T, logger *slog.Logger, mutate func(*config.Config)) *guardDaemon {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "guard.db")
	cfg.Socket.Path = filepath.Join(dir, "guard.sock")
	cfg.Artifacts.Dir = filepath.Join(dir, "art")
	cfg.Log.Level = "error"
	cfg.HTTP.Enabled = true
	cfg.HTTP.Listen = "127.0.0.1:0"
	if mutate != nil {
		mutate(&cfg)
	}
	if logger == nil {
		logger = observability.NewNopLogger()
	}
	app, err := application.New(context.Background(), &cfg, logger)
	if err != nil {
		t.Fatalf("application.New: %v", err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	srv := New(app, &cfg)
	t.Cleanup(srv.Close)
	return &guardDaemon{Srv: srv, Cfg: &cfg, Dir: dir}
}

// serve builds the transport for the loopback test address and serves
// it. It returns the server and the generated token ("" when none).
func (d *guardDaemon) serve(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	ht, err := NewHTTPTransport(d.Srv, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("NewHTTPTransport: %v", err)
	}
	ts := httptest.NewServer(ht)
	t.Cleanup(ts.Close)
	token := ""
	if ht.TokenFile() != "" {
		if token, err = client.ReadTokenFile(ht.TokenFile()); err != nil {
			t.Fatalf("token file: %v", err)
		}
	}
	return ts, token
}

const healthBody = `{"jsonrpc":"2.0","id":1,"method":"runtime.health","params":{}}`

// rpcRequest builds a well-formed, authenticated POST /rpc; tests then
// break exactly one property.
func rpcRequest(t *testing.T, url, token string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+"/rpc", strings.NewReader(healthBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func doReq(t *testing.T, req *http.Request) (int, string, http.Header) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func TestHTTPAcceptsWellFormedRequest(t *testing.T) {
	ts, token := newGuardDaemon(t, nil, nil).serve(t)
	status, body, _ := doReq(t, rpcRequest(t, ts.URL, token))
	if status != http.StatusOK || !strings.Contains(body, `"status"`) {
		t.Fatalf("good request: %d %s", status, body)
	}
	// "localhost" and a charset parameter are fine too.
	req := rpcRequest(t, ts.URL, token)
	req.Host = "localhost:7600"
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if status, body, _ := doReq(t, req); status != http.StatusOK {
		t.Fatalf("localhost host: %d %s", status, body)
	}
}

func TestHTTPRefusesBadHost(t *testing.T) {
	d := newGuardDaemon(t, nil, func(c *config.Config) {
		c.HTTP.AllowedHosts = []string{"sxh.internal", "other.internal:9000"}
	})
	ts, token := d.serve(t)
	for _, host := range []string{"evil.example", "evil.example:7600", "127.0.0.1.evil.example", "other.internal:9001", "10.1.2.3:7600"} {
		req := rpcRequest(t, ts.URL, token)
		req.Host = host
		status, body, _ := doReq(t, req)
		if status != http.StatusForbidden || !strings.Contains(body, "host not allowed") {
			t.Errorf("Host %q: %d %s, want 403 host not allowed", host, status, body)
		}
	}
	for _, host := range []string{"sxh.internal", "sxh.internal:1234", "SXH.internal", "other.internal:9000", "[::1]:7600", "127.0.0.2"} {
		req := rpcRequest(t, ts.URL, token)
		req.Host = host
		if status, body, _ := doReq(t, req); status != http.StatusOK {
			t.Errorf("Host %q: %d %s, want 200", host, status, body)
		}
	}
	// The auxiliary endpoints are behind the same check.
	for _, path := range []string{"/metrics", "/healthz", "/"} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Host = "evil.example"
		if status, _, _ := doReq(t, req); status != http.StatusForbidden {
			t.Errorf("GET %s with a foreign Host: %d, want 403", path, status)
		}
	}
}

func TestHTTPListenHostIsAllowed(t *testing.T) {
	d := newGuardDaemon(t, nil, func(c *config.Config) {
		c.Auth.Tokens = map[string]string{"tok-admin": "admin"}
	})
	g, err := newHTTPGuard(d.Srv.log, d.Srv.auth, d.Cfg, "192.0.2.10:7600")
	if err != nil {
		t.Fatal(err)
	}
	if !g.hostAllowed("192.0.2.10:7600") || g.hostAllowed("192.0.2.11:7600") || g.hostAllowed("") {
		t.Fatal("listen host check")
	}
	// A wildcard listen address names no host.
	g, err = newHTTPGuard(d.Srv.log, d.Srv.auth, d.Cfg, "0.0.0.0:7600")
	if err != nil {
		t.Fatal(err)
	}
	if g.hostAllowed("0.0.0.0:7600") || g.hostAllowed("192.0.2.10:7600") || !g.hostAllowed("localhost:7600") {
		t.Fatal("wildcard listen host check")
	}
}

func TestHTTPRefusesForeignOrigin(t *testing.T) {
	d := newGuardDaemon(t, nil, func(c *config.Config) {
		c.HTTP.AllowedOrigins = []string{"https://app.example"}
	})
	ts, token := d.serve(t)
	for _, origin := range []string{"http://evil.example", "null", "", "https://app.example.evil.example", "http://app.example", ts.URL} {
		req := rpcRequest(t, ts.URL, token)
		req.Header["Origin"] = []string{origin}
		status, body, hdr := doReq(t, req)
		if status != http.StatusForbidden || !strings.Contains(body, "origin not allowed") {
			t.Errorf("Origin %q: %d %s, want 403 origin not allowed", origin, status, body)
		}
		if hdr.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("Origin %q: CORS header granted", origin)
		}
	}
	// The drive-by request of the report: a "simple" cross-site POST.
	req := rpcRequest(t, ts.URL, "")
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Origin", "http://evil.example")
	if status, _, _ := doReq(t, req); status != http.StatusForbidden {
		t.Fatalf("drive-by POST: %d, want 403", status)
	}
	// A preflight from a foreign origin is not granted.
	pre, _ := http.NewRequest(http.MethodOptions, ts.URL+"/rpc", nil)
	pre.Header.Set("Origin", "http://evil.example")
	pre.Header.Set("Access-Control-Request-Method", "POST")
	pre.Header.Set("Access-Control-Request-Headers", "authorization, content-type")
	if status, _, hdr := doReq(t, pre); status != http.StatusForbidden || hdr.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("foreign preflight: %d %v", status, hdr)
	}

	// A listed origin is served, with its preflight, but still needs the token.
	pre.Header.Set("Origin", "https://app.example")
	if status, _, hdr := doReq(t, pre); status != http.StatusNoContent ||
		hdr.Get("Access-Control-Allow-Origin") != "https://app.example" ||
		!strings.Contains(hdr.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("allowed preflight: %d %v", status, hdr)
	}
	req = rpcRequest(t, ts.URL, token)
	req.Header.Set("Origin", "https://app.example")
	if status, body, hdr := doReq(t, req); status != http.StatusOK || hdr.Get("Access-Control-Allow-Origin") != "https://app.example" {
		t.Fatalf("allowed origin: %d %s", status, body)
	}
	req = rpcRequest(t, ts.URL, "")
	req.Header.Set("Origin", "https://app.example")
	if status, _, _ := doReq(t, req); status != http.StatusUnauthorized {
		t.Fatalf("allowed origin without token: %d, want 401", status)
	}
}

func TestHTTPRefusesNonJSONContentType(t *testing.T) {
	ts, token := newGuardDaemon(t, nil, nil).serve(t)
	for _, ct := range []string{"text/plain", "", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x", "text/plain; application/json"} {
		req := rpcRequest(t, ts.URL, token)
		if ct == "" {
			req.Header.Del("Content-Type")
		} else {
			req.Header.Set("Content-Type", ct)
		}
		status, body, _ := doReq(t, req)
		if status != http.StatusUnsupportedMediaType || !strings.Contains(body, "application/json") {
			t.Errorf("Content-Type %q: %d %s, want 415", ct, status, body)
		}
	}
}

func TestHTTPRefusesMissingOrWrongToken(t *testing.T) {
	ts, token := newGuardDaemon(t, nil, nil).serve(t)
	const wrong = "wrong-token-0123456789abcdef0123456789abcdef"
	cases := map[string]string{
		"missing":   "",
		"wrong":     "Bearer " + wrong,
		"truncated": "Bearer " + token[:len(token)-1],
		"basic":     "Basic " + token,
	}
	for name, authz := range cases {
		req := rpcRequest(t, ts.URL, "")
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		status, body, hdr := doReq(t, req)
		if status != http.StatusUnauthorized {
			t.Errorf("%s: %d %s, want 401", name, status, body)
		}
		if !strings.HasPrefix(hdr.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s: WWW-Authenticate = %q", name, hdr.Get("WWW-Authenticate"))
		}
		if strings.Contains(body, token) || strings.Contains(body, wrong) {
			t.Errorf("%s: the response echoes a token: %s", name, body)
		}
	}
	// The token is not accepted as a query parameter on /rpc.
	req := rpcRequest(t, ts.URL, "")
	req.URL.RawQuery = "token=" + token
	if status, _, _ := doReq(t, req); status != http.StatusUnauthorized {
		t.Fatalf("query token on /rpc: %d, want 401", status)
	}
	// Every endpoint needs the token: /metrics, /healthz and the index
	// answer nothing to an anonymous caller.
	for _, path := range []string{"/metrics", "/healthz", "/", "/nope"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET %s without token: %d, want 401", path, resp.StatusCode)
		}
	}
	get, _ := http.NewRequest(http.MethodGet, ts.URL+"/metrics", nil)
	get.Header.Set("Authorization", "Bearer "+token)
	if status, _, hdr := doReq(t, get); status != http.StatusOK || !strings.Contains(hdr.Get("Content-Type"), "text/plain") {
		t.Fatalf("metrics with token: %d", status)
	}
	// The SDK reports the refusal with its status.
	_, err := client.DialHTTP(context.Background(), ts.URL, client.Options{Token: wrong})
	var se *client.HTTPStatusError
	if !asStatusError(err, &se) || se.StatusCode != http.StatusUnauthorized {
		t.Fatalf("DialHTTP with a wrong token: %v", err)
	}
}

func asStatusError(err error, target **client.HTTPStatusError) bool {
	for err != nil {
		if se, ok := err.(*client.HTTPStatusError); ok {
			*target = se
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestHTTPConfiguredTokensReplaceGeneratedToken(t *testing.T) {
	d := newGuardDaemon(t, nil, nil)
	_, generated := d.serve(t)
	if generated == "" {
		t.Fatal("no generated token")
	}
	// The same data directory, now with auth.tokens: the generated token
	// stops working and its file is removed.
	d.Cfg.Auth.Tokens = map[string]string{"tok-observer": "observer"}
	d.Srv.auth = NewAuthorizer(d.Cfg.Auth)
	ts, none := d.serve(t)
	if none != "" {
		t.Fatal("token file reported with auth.tokens")
	}
	if _, err := os.Stat(config.HTTPTokenPath(d.Dir)); !os.IsNotExist(err) {
		t.Fatalf("stale token file kept: %v", err)
	}
	if status, _, _ := doReq(t, rpcRequest(t, ts.URL, generated)); status != http.StatusUnauthorized {
		t.Fatalf("generated token with auth.tokens: %d, want 401", status)
	}
	if status, _, _ := doReq(t, rpcRequest(t, ts.URL, "")); status != http.StatusUnauthorized {
		t.Fatalf("anonymous with auth.tokens: %d, want 401", status)
	}
	if status, body, _ := doReq(t, rpcRequest(t, ts.URL, "tok-observer")); status != http.StatusOK {
		t.Fatalf("configured token: %d %s", status, body)
	}
}

func wsURLOf(ts *httptest.Server) string {
	return "ws://" + strings.TrimPrefix(ts.URL, "http://") + "/ws"
}

func TestWSUpgradeRefusals(t *testing.T) {
	d := newGuardDaemon(t, nil, func(c *config.Config) {
		c.HTTP.AllowedOrigins = []string{"https://app.example"}
	})
	ts, token := d.serve(t)
	dial := func(h http.Header, query string) (int, error) {
		conn, resp, err := websocket.DefaultDialer.Dial(wsURLOf(ts)+query, h)
		if err == nil {
			conn.Close()
			return http.StatusSwitchingProtocols, nil
		}
		if resp == nil {
			return 0, err
		}
		return resp.StatusCode, err
	}
	auth := func() http.Header { return http.Header{"Authorization": []string{"Bearer " + token}} }

	// A foreign Origin is refused even with a valid token.
	h := auth()
	h.Set("Origin", "http://evil.example")
	if status, err := dial(h, ""); err == nil || status != http.StatusForbidden {
		t.Fatalf("ws upgrade with a foreign Origin: %d %v, want 403", status, err)
	}
	// Same-host origins are foreign too unless listed.
	h = auth()
	h.Set("Origin", ts.URL)
	if status, err := dial(h, ""); err == nil || status != http.StatusForbidden {
		t.Fatalf("ws upgrade with the daemon's own origin: %d %v, want 403", status, err)
	}
	// No token, wrong token.
	if status, err := dial(nil, ""); err == nil || status != http.StatusUnauthorized {
		t.Fatalf("anonymous ws upgrade: %d %v, want 401", status, err)
	}
	if status, err := dial(nil, "?token=nope"); err == nil || status != http.StatusUnauthorized {
		t.Fatalf("ws upgrade with a wrong token: %d %v, want 401", status, err)
	}
	// A foreign Host.
	hostDialer := *websocket.DefaultDialer
	h = auth()
	h.Set("Host", "evil.example")
	if _, resp, err := hostDialer.Dial(wsURLOf(ts), h); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("ws upgrade with a foreign Host: %v %v, want 403", resp, err)
	}
	// Accepted: header token, query token (browsers), listed origin.
	if status, err := dial(auth(), ""); err != nil {
		t.Fatalf("ws upgrade with token: %d %v", status, err)
	}
	if status, err := dial(nil, "?token="+token); err != nil {
		t.Fatalf("ws upgrade with query token: %d %v", status, err)
	}
	h = auth()
	h.Set("Origin", "https://app.example")
	if status, err := dial(h, ""); err != nil {
		t.Fatalf("ws upgrade from a listed origin: %d %v", status, err)
	}
	// The SDK surfaces the refusal status.
	_, err := client.DialWS(context.Background(), wsURLOf(ts), client.Options{Token: "nope"})
	var se *client.HTTPStatusError
	if !asStatusError(err, &se) || se.StatusCode != http.StatusUnauthorized {
		t.Fatalf("DialWS with a wrong token: %v", err)
	}
}

func TestHTTPTokenFileModeAndReuse(t *testing.T) {
	d := newGuardDaemon(t, nil, nil)
	path := config.HTTPTokenPath(d.Dir)
	_, first := d.serve(t)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode = %o, want 600", fi.Mode().Perm())
	}
	if len(first) < 40 {
		t.Fatalf("token too short: %d characters", len(first))
	}
	// A restart (a new transport on the same data directory) reuses it.
	_, second := d.serve(t)
	if second != first {
		t.Fatal("the token changed across a restart")
	}
	// No temporary file is left behind.
	entries, _ := os.ReadDir(d.Dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".http.token-") {
			t.Fatalf("temporary token file left: %s", e.Name())
		}
	}
	// A token file that others can read is not trusted: it is replaced.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	_, third := d.serve(t)
	if third == first {
		t.Fatal("a world-readable token was reused")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("replaced token file mode = %o", fi.Mode().Perm())
	}
	// A corrupt or short file is replaced as well.
	if err := os.WriteFile(path, []byte("short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, fourth := d.serve(t); fourth == "short" || len(fourth) < 40 {
		t.Fatalf("short token reused: %q", fourth)
	}
	// Distinct data directories get distinct tokens.
	if _, other := newGuardDaemon(t, nil, nil).serve(t); other == third {
		t.Fatal("two daemons generated the same token")
	}
}

// syncBuffer is a goroutine-safe log sink.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestHTTPInsecureNoAuthWarnsAndServes(t *testing.T) {
	var logs syncBuffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	d := newGuardDaemon(t, logger, func(c *config.Config) { c.HTTP.InsecureNoAuth = true })
	if err := d.Cfg.Validate(); err != nil {
		t.Fatalf("loopback opt-out must validate: %v", err)
	}
	// A token from an earlier, authenticated run must not survive.
	if err := os.WriteFile(config.HTTPTokenPath(d.Dir), []byte(strings.Repeat("a", 43)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ts, token := d.serve(t)
	if token != "" {
		t.Fatal("token generated despite insecure_no_auth")
	}
	if _, err := os.Stat(config.HTTPTokenPath(d.Dir)); !os.IsNotExist(err) {
		t.Fatalf("stale token file kept: %v", err)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "AUTHENTICATION IS DISABLED") || !strings.Contains(out, "insecure_no_auth") {
		t.Fatalf("no loud warning at startup:\n%s", out)
	}
	// No token needed, admin role.
	req := rpcRequest(t, ts.URL, "")
	if status, body, _ := doReq(t, req); status != http.StatusOK {
		t.Fatalf("opt-out request: %d %s", status, body)
	}
	// The browser defences stay on.
	req = rpcRequest(t, ts.URL, "")
	req.Header.Set("Origin", "http://evil.example")
	if status, _, _ := doReq(t, req); status != http.StatusForbidden {
		t.Fatalf("opt-out with a foreign Origin: %d, want 403", status)
	}
	req = rpcRequest(t, ts.URL, "")
	req.Host = "evil.example"
	if status, _, _ := doReq(t, req); status != http.StatusForbidden {
		t.Fatalf("opt-out with a foreign Host: %d, want 403", status)
	}
	req = rpcRequest(t, ts.URL, "")
	req.Header.Set("Content-Type", "text/plain")
	if status, _, _ := doReq(t, req); status != http.StatusUnsupportedMediaType {
		t.Fatalf("opt-out with text/plain: %d, want 415", status)
	}
}

func TestHTTPNonLoopbackListenRules(t *testing.T) {
	// The opt-out is refused beyond loopback, with or without tokens.
	for _, tokens := range []map[string]string{nil, {"tok-admin": "admin"}} {
		d := newGuardDaemon(t, nil, func(c *config.Config) {
			c.HTTP.InsecureNoAuth = true
			c.Auth.Tokens = tokens
		})
		for _, addr := range []string{"0.0.0.0:0", ":0", "[::]:0", "192.0.2.10:7600", "example.internal:7600"} {
			if _, err := NewHTTPTransport(d.Srv, addr); err == nil || !strings.Contains(err.Error(), "insecure_no_auth") {
				t.Errorf("insecure_no_auth on %s (tokens=%v): err=%v, want a refusal", addr, tokens != nil, err)
			}
			d.Cfg.HTTP.Listen = addr
			if err := d.Cfg.Validate(); err == nil || !strings.Contains(err.Error(), "insecure_no_auth") {
				t.Errorf("Validate insecure_no_auth on %s: %v", addr, err)
			}
		}
	}
	// Without auth.tokens a non-loopback listener does not start: the
	// generated token is for local use only.
	d := newGuardDaemon(t, nil, nil)
	for _, addr := range []string{"0.0.0.0:0", ":0", "192.0.2.10:7600"} {
		if _, err := NewHTTPTransport(d.Srv, addr); err == nil || !strings.Contains(err.Error(), "auth.tokens") {
			t.Errorf("non-loopback %s without tokens: err=%v, want a refusal", addr, err)
		}
		d.Cfg.HTTP.Listen = addr
		if err := d.Cfg.Validate(); err == nil || !strings.Contains(err.Error(), "auth.tokens") {
			t.Errorf("Validate non-loopback %s without tokens: %v", addr, err)
		}
	}
	if _, err := os.Stat(config.HTTPTokenPath(d.Dir)); !os.IsNotExist(err) {
		t.Fatal("a refused listener wrote a token file")
	}
	// With explicit tokens it starts, and writes no token file.
	d = newGuardDaemon(t, nil, func(c *config.Config) { c.Auth.Tokens = map[string]string{"tok-admin": "admin"} })
	ht, err := NewHTTPTransport(d.Srv, "0.0.0.0:0")
	if err != nil {
		t.Fatalf("non-loopback with tokens: %v", err)
	}
	if ht.TokenFile() != "" {
		t.Fatal("token file with auth.tokens")
	}
}

func TestRefusalLogIsRateLimited(t *testing.T) {
	var logs syncBuffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ts, token := newGuardDaemon(t, logger, nil).serve(t)
	const secret = "secret-token-that-must-not-be-logged-0123456789"
	for i := 0; i < 40; i++ {
		req := rpcRequest(t, ts.URL, secret)
		req.URL.RawQuery = "token=" + secret
		if status, _, _ := doReq(t, req); status != http.StatusUnauthorized {
			t.Fatalf("status %d", status)
		}
	}
	out := logs.String()
	if n := strings.Count(out, "http request refused"); n == 0 || n > refusalBurst {
		t.Fatalf("%d refusal log lines for 40 refusals, want 1..%d", n, refusalBurst)
	}
	if strings.Contains(out, secret) || strings.Contains(out, token) {
		t.Fatalf("a token was logged:\n%s", out)
	}

	// The limiter refills and reports what it suppressed.
	var l refusalLog
	now := time.Unix(1000, 0)
	for i := 0; i < refusalBurst; i++ {
		if ok, _ := l.allow(now); !ok {
			t.Fatalf("burst entry %d suppressed", i)
		}
	}
	for i := 0; i < 3; i++ {
		if ok, _ := l.allow(now); ok {
			t.Fatal("entry beyond the burst logged")
		}
	}
	if ok, suppressed := l.allow(now.Add(refusalInterval)); !ok || suppressed != 3 {
		t.Fatalf("after the interval: ok=%v suppressed=%d", ok, suppressed)
	}
}

func TestCapabilitiesAdvertiseHTTPAuthToken(t *testing.T) {
	for _, f := range Features() {
		if f == FeatureHTTPAuthToken {
			return
		}
	}
	t.Fatalf("%s is not advertised in runtime.capabilities features", FeatureHTTPAuthToken)
}

// TestSDKFindsGeneratedToken proves local use stays zero-config: with no
// token in the options, the SDK reads <SXH_DATA_DIR>/http.token for a
// loopback URL, over HTTP and over WebSocket.
func TestSDKFindsGeneratedToken(t *testing.T) {
	d := newGuardDaemon(t, nil, nil)
	ts, _ := d.serve(t)
	ctx := context.Background()

	t.Setenv("SXH_DATA_DIR", t.TempDir()) // no token file there
	if _, err := client.DialHTTP(ctx, ts.URL, client.Options{}); err == nil {
		t.Fatal("DialHTTP without a token must be refused")
	}
	// An explicit token file.
	c, err := client.DialHTTP(ctx, ts.URL, client.Options{TokenFile: config.HTTPTokenPath(d.Dir)})
	if err != nil {
		t.Fatalf("DialHTTP with TokenFile: %v", err)
	}
	c.Close()
	if _, err := client.DialHTTP(ctx, ts.URL, client.Options{TokenFile: filepath.Join(d.Dir, "missing")}); err == nil {
		t.Fatal("a missing explicit token file must be an error")
	}

	t.Setenv("SXH_DATA_DIR", d.Dir)
	c, err = client.DialHTTP(ctx, ts.URL, client.Options{})
	if err != nil {
		t.Fatalf("DialHTTP with the default token file: %v", err)
	}
	if _, err := c.Health(ctx); err != nil {
		t.Fatalf("health over http: %v", err)
	}
	c.Close()
	wc, err := client.DialWS(ctx, wsURLOf(ts), client.Options{})
	if err != nil {
		t.Fatalf("DialWS with the default token file: %v", err)
	}
	if _, err := wc.Health(ctx); err != nil {
		t.Fatalf("health over ws: %v", err)
	}
	wc.Close()
}
