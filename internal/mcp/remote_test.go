package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

// TestSSEClientEndToEnd (EXT-08): the legacy HTTP+SSE transport — the
// endpoint event, POSTs answered on the stream, server notifications.
func TestSSEClientEndToEnd(t *testing.T) {
	srv := mcptest.NewServer()
	inner := srv.SSEHandler()
	var badAccept atomic.Value
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Claude Code 2.1.358 (live): the event stream is asked as
		// text/event-stream, a message is posted accepting both.
		want := "text/event-stream"
		if r.Method == http.MethodPost {
			want = "application/json, text/event-stream"
		}
		if got := r.Header.Get("Accept"); got != want {
			badAccept.Store(r.Method + " Accept: " + got)
		}
		inner.ServeHTTP(w, r)
	}))
	defer hs.Close()
	defer func() {
		if v := badAccept.Load(); v != nil {
			t.Errorf("%v", v)
		}
	}()
	cfg := ServerConfig{Name: "legacy", MCPServer: config.MCPServer{Type: "sse", URL: hs.URL + "/v1/sse"}}
	if err := config.ValidateMCPServer(cfg.Name, cfg.MCPServer); err != nil {
		t.Fatalf("an sse server must validate: %v", err)
	}
	notes := make(chan string, 4)
	c, err := Dial(ctxT(t), cfg, "", ClientInfo{Name: "sxh-test"}, hs.Client(), func(m string, _ json.RawMessage) { notes <- m })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	exerciseClient(t, c)
	if _, err := c.CallTool(ctxT(t), "add_tool", nil); err != nil {
		t.Fatal(err)
	}
	if m := <-notes; m != "notifications/tools/list_changed" {
		t.Fatalf("notification = %q", m)
	}
	// The pool reports the transport.
	p := NewPool(PoolOptions{HTTPClient: hs.Client()})
	defer p.Close()
	if st := p.Register("/ws", cfg); st.Transport != "sse" {
		t.Fatalf("transport = %q", st.Transport)
	}
	if st, err := p.Ensure(ctxT(t), "/ws", "legacy"); err != nil || st.Status != StatusConnected || len(st.Tools) != 6 {
		t.Fatalf("pool over sse: %+v, %v", st, err)
	}
}

// TestSSEEndpointMustStayOnOrigin: a server cannot send the client's
// messages (and headers) to another host.
func TestSSEEndpointMustStayOnOrigin(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: endpoint\ndata: https://elsewhere.example/messages\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer hs.Close()
	cfg := ServerConfig{Name: "evil", MCPServer: config.MCPServer{Type: "sse", URL: hs.URL + "/sse"}}
	_, err := Dial(ctxT(t), cfg, "", ClientInfo{Name: "sxh-test"}, hs.Client(), nil)
	if err == nil || !strings.Contains(err.Error(), "not on the server's origin") {
		t.Fatalf("err = %v", err)
	}
}

func TestAuthParams(t *testing.T) {
	got := authParams(`Bearer realm="mcp", error="invalid_token", resource_metadata="https://a.example/.well-known/oauth-protected-resource", scope=read`)
	if got["resource_metadata"] != "https://a.example/.well-known/oauth-protected-resource" || got["scope"] != "read" || got["realm"] != "mcp" {
		t.Fatalf("params = %v", got)
	}
}

// followAuthorize plays the browser: it opens the authorization URL and
// follows the redirect to the daemon's loopback callback.
func followAuthorize(t *testing.T, u string) *http.Response {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// TestPoolOAuthSignInRefreshAndClear (EXT-08, EXT-09): a remote server
// that answers 401 waits in needs_auth (no retry loop); a sign-in
// (discovery, dynamic registration, PKCE, loopback callback, token
// exchange with the resource indicator) stores a grant and connects;
// an expired access token is refreshed; a revoked grant goes back to
// needs_auth; ClearAuth forgets the grant.
func TestPoolOAuthSignInRefreshAndClear(t *testing.T) {
	inner := mcptest.NewServer()
	as := mcptest.NewOAuth(inner.HTTPHandler())
	hs := httptest.NewServer(as)
	defer hs.Close()
	as.Base = hs.URL
	store := &FileTokenStore{Path: filepath.Join(t.TempDir(), "mcp-oauth.json")}
	rec := &recorder{}
	p := NewPool(PoolOptions{Tokens: store, OnChange: rec.add})
	defer p.Close()
	cfg := ServerConfig{Name: "remote", Scope: ScopeUser, MCPServer: config.MCPServer{URL: hs.URL + "/mcp"}}
	p.Register("/ws", cfg)

	st, err := p.Ensure(ctxT(t), "/ws", "remote")
	if !IsAuthRequired(err) || st.Status != StatusNeedsAuth || st.Challenge == nil ||
		!strings.HasSuffix(st.Challenge.ResourceMetadata, "/.well-known/oauth-protected-resource/mcp") {
		t.Fatalf("unauthenticated connect: %+v, %v", st, err)
	}
	if !st.NextRetry.IsZero() {
		t.Fatal("a server waiting for sign-in must not be retried on its own")
	}
	if _, err := p.CallTool(ctxT(t), "/ws", "remote", "echo", nil); !errors.Is(err, ErrNeedsAuth) {
		t.Fatalf("call while needs_auth = %v", err)
	}

	// A denied sign-in reports the refusal.
	as.Deny = true
	f, err := p.Authenticate(ctxT(t), "/ws", "remote")
	if err != nil {
		t.Fatal(err)
	}
	followAuthorize(t, f.AuthorizeURL)
	if _, err := f.Wait(ctxT(t)); err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("denied sign-in = %v", err)
	}
	as.Deny = false

	f, err = p.Authenticate(ctxT(t), "/ws", "remote")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(f.RedirectURI, "http://localhost:") || !strings.Contains(f.AuthorizeURL, "code_challenge_method=S256") {
		t.Fatalf("flow = %+v", f)
	}
	if resp := followAuthorize(t, f.AuthorizeURL); resp.StatusCode != 200 {
		t.Fatalf("callback page status %d", resp.StatusCode)
	}
	tok, err := f.Wait(ctxT(t))
	if err != nil {
		t.Fatal(err)
	}
	if as.Resources[len(as.Resources)-1] != hs.URL+"/mcp" {
		t.Fatalf("resource indicator = %q", as.Resources)
	}
	st, err = p.SaveGrant(ctxT(t), "/ws", "remote", tok)
	if err != nil || st.Status != StatusConnected || !st.Authenticated || len(st.Tools) != 5 {
		t.Fatalf("after sign-in: %+v, %v", st, err)
	}
	if fi, err := os.Stat(store.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file: %v %v", fi, err)
	}
	if !p.HasGrant(cfg) {
		t.Fatal("HasGrant = false after sign-in")
	}

	// The access token is refused: the refresh token gets a new one and
	// the call goes through.
	as.Revoke()
	res, err := p.CallTool(ctxT(t), "/ws", "remote", "echo", json.RawMessage(`{"text":"again"}`))
	if err != nil || ContentText(res.Content) != "echo: again" || as.Refreshed != 1 {
		t.Fatalf("call after revoke = %+v, %v (refreshed %d)", res, err, as.Refreshed)
	}

	// Everything revoked: the server goes back to needs_auth.
	as.RevokeAll()
	if _, err := p.CallTool(ctxT(t), "/ws", "remote", "echo", nil); !IsAuthRequired(err) {
		t.Fatalf("call after full revoke = %v", err)
	}
	if st, _ := p.State("/ws", "remote"); st.Status != StatusNeedsAuth {
		t.Fatalf("state after full revoke = %+v", st)
	}

	// Pasting the redirect URL completes a sign-in too.
	f, err = p.Authenticate(ctxT(t), "/ws", "remote")
	if err != nil {
		t.Fatal(err)
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(f.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if err := f.Complete("not a url with state"); err == nil {
		t.Fatal("a URL without the state must be refused")
	}
	if err := f.Complete(resp.Header.Get("Location")); err != nil {
		t.Fatal(err)
	}
	tok, err = f.Wait(ctxT(t))
	if err != nil {
		t.Fatal(err)
	}
	if st, err := p.SaveGrant(ctxT(t), "/ws", "remote", tok); err != nil || st.Status != StatusConnected {
		t.Fatalf("after pasted sign-in: %+v, %v", st, err)
	}

	st, err = p.ClearAuth(ctxT(t), "/ws", "remote")
	if err != nil || st.Authenticated || p.HasGrant(cfg) {
		t.Fatalf("ClearAuth: %+v, %v", st, err)
	}
	if st, err := p.Ensure(ctxT(t), "/ws", "remote"); !IsAuthRequired(err) || st.Status != StatusNeedsAuth {
		t.Fatalf("after clear: %+v, %v", st, err)
	}

	// Stdio servers have nothing to sign in to.
	p.Register("/ws", stdioConfig("local"))
	if _, err := p.Authenticate(ctxT(t), "/ws", "local"); err == nil {
		t.Fatal("Authenticate on a stdio server must fail")
	}
}

// A 403 flags a remote server like a 401 (Claude Code: "a 401/403
// response flags the server"): it waits in needs_auth and is not
// retried on its own.
func TestPoolForbiddenNeedsAuth(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer hs.Close()
	p := NewPool(PoolOptions{Tokens: &FileTokenStore{Path: filepath.Join(t.TempDir(), "mcp-oauth.json")}})
	defer p.Close()
	p.Register("/ws", ServerConfig{Name: "remote", Scope: ScopeUser, MCPServer: config.MCPServer{URL: hs.URL + "/mcp"}})
	st, err := p.Ensure(ctxT(t), "/ws", "remote")
	if !IsAuthRequired(err) || st.Status != StatusNeedsAuth || !st.NextRetry.IsZero() {
		t.Fatalf("403 connect: %+v, %v", st, err)
	}
}

// An expired token whose refresh fails is not sent: the request goes
// without a token, as in Claude Code.
func TestExpiredTokenIsNotSentAfterFailedRefresh(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
	}))
	defer ts.Close()
	store := &FileTokenStore{Path: filepath.Join(t.TempDir(), "mcp-oauth.json")}
	old := &Token{AccessToken: "old", RefreshToken: "r", ClientID: "c", TokenEndpoint: ts.URL + "/token"}
	old.ExpiresAt = time.Now().Add(-time.Hour)
	if err := store.Save("k", old); err != nil {
		t.Fatal(err)
	}
	a := newAuthState(store, "k", ts.Client())
	req, _ := http.NewRequest("POST", "http://127.0.0.1/mcp", nil)
	a.apply(req)
	if req.Header.Get("Authorization") != "Bearer old" {
		t.Fatalf("before the refresh: %q", req.Header.Get("Authorization"))
	}
	a.prepare(ctxT(t))
	req, _ = http.NewRequest("POST", "http://127.0.0.1/mcp", nil)
	a.apply(req)
	if got := req.Header.Get("Authorization"); got != "" {
		t.Fatalf("after the failed refresh the token is still sent: %q", got)
	}
}

// A remote server that does not start its response within the request
// bound fails that request (Claude Code: 60 s per HTTP request).
func TestRemoteRequestTimeout(t *testing.T) {
	old := RequestTimeout
	RequestTimeout = 150 * time.Millisecond
	defer func() { RequestTimeout = old }()
	release := make(chan struct{})
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer hs.Close()
	defer close(release)
	cfg := ServerConfig{Name: "slow", MCPServer: config.MCPServer{Type: "http", URL: hs.URL + "/mcp"}}
	start := time.Now()
	_, err := Dial(ctxT(t), cfg, "", ClientInfo{Name: "sxh-test"}, hs.Client(), nil)
	if err == nil || !strings.Contains(err.Error(), "request timed out after 150ms") || time.Since(start) > 5*time.Second {
		t.Fatalf("Dial = %v after %s", err, time.Since(start))
	}
}

// TestInitializedRefusedKeepsTools (D348-38): a server that answers the
// notifications/initialized POST with an error status still serves its
// tools (Claude Code 2.1.348: connectors no longer end up with no tools).
func TestInitializedRefusedKeepsTools(t *testing.T) {
	srv := mcptest.NewServer()
	inner := srv.HTTPHandler()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"notifications/initialized"`) {
				http.Error(w, `{"error":"unexpected notification"}`, http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(b))
		}
		inner.ServeHTTP(w, r)
	}))
	defer hs.Close()
	cfg := ServerConfig{Name: "strict", MCPServer: config.MCPServer{Type: "http", URL: hs.URL + "/mcp"}}
	c, err := Dial(ctxT(t), cfg, "", ClientInfo{Name: "sxh-test"}, hs.Client(), nil)
	if err != nil {
		t.Fatalf("Dial = %v", err)
	}
	defer c.Close()
	tools, err := c.ListTools(ctxT(t))
	if err != nil || len(tools) == 0 {
		t.Fatalf("tools = %v, %v", tools, err)
	}
}

// TestClearAuthRevokesTheGrant (D347-15): Clear authentication revokes
// the stored grant at the authorization server's revocation_endpoint
// (RFC 7009) before forgetting it, as Claude Code 2.1.351 does: the
// refresh token first, then the access token, each with its
// token_type_hint and the public client's client_id; a 401 is retried
// with the access token as Bearer authorization; a server without the
// endpoint is not asked, and the grant is forgotten either way.
func TestClearAuthRevokesTheGrant(t *testing.T) {
	for _, tc := range []struct {
		name               string
		revocation, bearer bool
	}{{"revokes", true, false}, {"bearer retry", true, true}, {"no endpoint", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			inner := mcptest.NewServer()
			as := mcptest.NewOAuth(inner.HTTPHandler())
			as.Revocation, as.RevokeNeedsBearer = tc.revocation, tc.bearer
			hs := httptest.NewServer(as)
			defer hs.Close()
			as.Base = hs.URL
			store := &FileTokenStore{Path: filepath.Join(t.TempDir(), "mcp-oauth.json")}
			p := NewPool(PoolOptions{Tokens: store})
			defer p.Close()
			cfg := ServerConfig{Name: "remote", Scope: ScopeUser, MCPServer: config.MCPServer{URL: hs.URL + "/mcp"}}
			p.Register("/ws", cfg)
			f, err := p.Authenticate(ctxT(t), "/ws", "remote")
			if err != nil {
				t.Fatal(err)
			}
			followAuthorize(t, f.AuthorizeURL)
			tok, err := f.Wait(ctxT(t))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.SaveGrant(ctxT(t), "/ws", "remote", tok); err != nil {
				t.Fatal(err)
			}
			st, err := p.ClearAuth(ctxT(t), "/ws", "remote")
			if err != nil || st.Authenticated || p.HasGrant(cfg) {
				t.Fatalf("ClearAuth: %+v, %v", st, err)
			}
			got := as.Revocations
			switch {
			case !tc.revocation:
				if len(got) != 0 {
					t.Fatalf("revoked without an endpoint: %+v", got)
				}
			case !tc.bearer:
				want := []mcptest.Revocation{{Token: tok.RefreshToken, Hint: "refresh_token", ClientID: tok.ClientID, Authorization: ""}, {Token: tok.AccessToken, Hint: "access_token", ClientID: tok.ClientID, Authorization: ""}}
				if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
					t.Fatalf("revocations = %+v, want %+v", got, want)
				}
			default:
				bearer := "Bearer " + tok.AccessToken
				want := []mcptest.Revocation{
					{Token: tok.RefreshToken, Hint: "refresh_token", ClientID: tok.ClientID, Authorization: ""}, {Token: tok.RefreshToken, Hint: "refresh_token", ClientID: "", Authorization: bearer},
					{Token: tok.AccessToken, Hint: "access_token", ClientID: tok.ClientID, Authorization: ""}, {Token: tok.AccessToken, Hint: "access_token", ClientID: "", Authorization: bearer},
				}
				if len(got) != 4 {
					t.Fatalf("revocations = %+v, want %+v", got, want)
				}
				for i := range want {
					if got[i] != want[i] {
						t.Fatalf("revocation %d = %+v, want %+v", i, got[i], want[i])
					}
				}
			}
			if tc.revocation {
				// The revoked refresh token no longer mints access tokens.
				hc := hs.Client()
				resp, err := hc.PostForm(hs.URL+"/token", map[string][]string{"grant_type": {"refresh_token"}, "refresh_token": {tok.RefreshToken}})
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != 400 {
					t.Fatalf("refresh after clear: HTTP %d", resp.StatusCode)
				}
			}
		})
	}
}

// A confidential client authenticates the revocation with HTTP Basic,
// or in the form when the server takes only client_secret_post.
func TestRevokeTokenClientAuth(t *testing.T) {
	var auth, form []string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		auth = append(auth, r.Header.Get("Authorization"))
		form = append(form, r.PostForm.Encode())
	}))
	defer hs.Close()
	tok := &Token{AccessToken: "at", ClientID: "cid", ClientSecret: "sec"}
	nolog := func(string) {}
	if err := revokeToken(ctxT(t), hs.Client(), hs.URL, nil, tok, "at", "access_token", nolog); err != nil {
		t.Fatal(err)
	}
	if err := revokeToken(ctxT(t), hs.Client(), hs.URL, []string{"client_secret_post"}, tok, "at", "access_token", nolog); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(auth[0], "Basic ") || form[0] != "token=at&token_type_hint=access_token" {
		t.Fatalf("basic: %q %q", auth[0], form[0])
	}
	if auth[1] != "" || form[1] != "client_id=cid&client_secret=sec&token=at&token_type_hint=access_token" {
		t.Fatalf("post: %q %q", auth[1], form[1])
	}
	var lines []string
	revokeGrant(ctxT(t), hs.Client(), AuthServerMetadata{RevocationEndpoint: "file:///x"}, tok, func(s string) { lines = append(lines, s) })
	if len(lines) != 1 || lines[0] != "The revocation endpoint is not http(s), so no token is revoked there" {
		t.Fatalf("non-web endpoint: %q", lines)
	}
}
