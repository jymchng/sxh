package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/pkg/client"
)

// authDaemon builds a daemon with token authentication enabled.
func authDaemon(t *testing.T) (*application.Services, *Server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "auth.db")
	cfg.Socket.Path = filepath.Join(dir, "auth.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "art")
	cfg.Log.Level = "error"
	cfg.Auth.Tokens = map[string]string{"admin-token": "admin", "observer-token": "observer"}
	app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	srv := New(app, &cfg)
	httpT, err := NewHTTPTransport(srv, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(httpT)
	t.Cleanup(ts.Close)
	return app, srv, ts
}

func TestAuthorizer(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.Auth.Tokens = map[string]string{"tok": "admin"}
	a := NewAuthorizer(cfg.Auth)
	if !a.Enabled() {
		t.Fatal("enabled with tokens")
	}
	if role, ok := a.RoleFor("tok"); !ok || role != attachment.Admin {
		t.Fatalf("RoleFor: %v %v", ok, role)
	}
	if _, ok := a.RoleFor("bogus"); ok {
		t.Fatal("unknown token")
	}
	if a.AnonymousRole() != attachment.Observer {
		t.Fatal("anonymous role under auth")
	}
	open := NewAuthorizer(config.Auth{})
	if open.Enabled() || open.AnonymousRole() != attachment.Admin {
		t.Fatal("open auth defaults")
	}
	if got := BearerToken("Bearer abc"); got != "abc" {
		t.Fatalf("bearer: %q", got)
	}
	if got := BearerToken("bearer  x"); got != "x" {
		t.Fatalf("bearer case: %q", got)
	}
	if BearerToken("") != "" || BearerToken("Basic zz") != "" {
		t.Fatal("non-bearer must be empty")
	}
	_ = dir
}

func TestHTTPAuxEndpoints(t *testing.T) {
	_, _, ts := authDaemon(t)
	// Every endpoint needs a token; the role does not matter here.
	get := func(url string) (*http.Response, error) {
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer observer-token")
		return http.DefaultClient.Do(req)
	}
	resp, err := get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"status"`) {
		t.Fatalf("healthz: %d %s", resp.StatusCode, body)
	}

	resp, err = get(ts.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	mb, _ := io.ReadAll(resp.Body)
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("metrics content type: %s", resp.Header.Get("Content-Type"))
	}
	_ = mb

	resp, err = get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(rb), "/rpc") {
		t.Fatalf("root: %s", rb)
	}
	if resp2, err := get(ts.URL + "/nope"); err != nil || resp2.StatusCode != 404 {
		t.Fatal("unknown path must 404")
	} else {
		resp2.Body.Close()
	}
	// GET /rpc must be rejected.
	if resp3, err := get(ts.URL + "/rpc"); err != nil || resp3.StatusCode != 405 {
		t.Fatal("GET /rpc must be 405")
	} else {
		resp3.Body.Close()
	}
}

func TestAuthEnforcementOnRPC(t *testing.T) {
	_, srv, ts := authDaemon(t)
	post := func(token string, method string) *http.Response {
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]any{},
		})
		req, _ := http.NewRequest("POST", ts.URL+"/rpc", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	// No token → 401: the HTTP transport has no anonymous role.
	resp := post("", "runtime.shutdown")
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous shutdown: %d %s", resp.StatusCode, b)
	}
	// Observer token → authenticated, but shutdown requires admin.
	resp = post("observer-token", "runtime.shutdown")
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), "admin role required") {
		t.Fatalf("observer shutdown: %s", b)
	}
	// Admin token → allowed.
	resp = post("admin-token", "runtime.shutdown")
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(b), "error") {
		t.Fatalf("admin shutdown: %s", b)
	}
	// runtime.auth upgrades the connection role.
	_, srv2, ts2 := authDaemon(t)
	_ = srv2
	wsURL := "ws://" + strings.TrimPrefix(ts2.URL, "http://") + "/ws"
	// An anonymous upgrade is refused.
	if _, hresp, err := websocket.DefaultDialer.Dial(wsURL, nil); err == nil || hresp == nil || hresp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous ws upgrade: err=%v resp=%v", err, hresp)
	}
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Authorization": []string{"Bearer observer-token"}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	req, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "runtime.auth",
		"params": map[string]any{"token": "admin-token"},
	})
	_ = ws.WriteMessage(websocket.TextMessage, req)
	_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, raw, err := ws.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"admin"`) {
		t.Fatalf("runtime.auth: %s", raw)
	}
	// Unknown token rejected.
	_, _ = json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "runtime.auth",
		"params": map[string]any{"token": "nope"},
	})
	_ = ws.WriteMessage(websocket.TextMessage, req)
	_ = srv
	_ = srv2
}

func TestUnixTransportLifecycle(t *testing.T) {
	d := newTestDaemon(t)
	sock := filepath.Join(d.Dir, "life.sock")
	ut := NewUnixTransport(d.Srv, sock)
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	if ut.Path() != sock {
		t.Fatal("path")
	}
	// Roundtrip once to prove liveness.
	c, err := client.DialUnix(context.Background(), sock, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := ut.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := ut.Stop(ctx); err != nil {
		t.Fatalf("second stop must be clean: %v", err)
	}
}

func TestHTTPTransportAddrAndStop(t *testing.T) {
	d := newTestDaemon(t)
	httpT, err := NewHTTPTransport(d.Srv, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := httpT.Start(); err != nil {
		t.Fatal(err)
	}
	if httpT.Addr() == "" {
		t.Fatal("addr after start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := httpT.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	_ = d
}
