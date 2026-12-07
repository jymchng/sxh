package extmodule_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestMCPOAuthSignInAndLocalScope (EXT-08, EXT-09): a remote server
// that answers 401 is listed needs_auth; mcp.authenticate returns the
// page to open and the browser's redirect to the daemon's loopback
// finishes the sign-in (the server connects, auth "authenticated");
// mcp.clear_auth forgets the grant; mcp.complete_auth accepts a pasted
// redirect URL. Local-scope servers (~/.sxh.json,
// projects["<workspace>"].mcpServers) load without approval, over stdio and
// the legacy SSE transport, and shadow user servers of the same name.
func TestMCPOAuthSignInAndLocalScope(t *testing.T) {
	t.Parallel()
	as := mcptest.NewOAuth(mcptest.NewServer().HTTPHandler())
	hs := httptest.NewServer(as)
	// Cleanups, not defers: they run after the daemon (registered later)
	// has stopped and dropped its streams.
	t.Cleanup(hs.Close)
	as.Base = hs.URL
	sse := httptest.NewServer(mcptest.NewServer().SSEHandler())
	t.Cleanup(sse.Close)

	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{
			"remote": {URL: hs.URL + "/mcp"},
			"mine":   {URL: "https://shadowed.example/mcp"},
		}
	}})
	e.write("~/.sxh.json", mustJSON(map[string]any{"projects": map[string]any{
		e.ws:         map[string]any{"mcpServers": map[string]any{"mine": mcpServerJSON(), "old": map[string]any{"type": "sse", "url": sse.URL + "/sse"}}},
		"/elsewhere": map[string]any{"mcpServers": map[string]any{"other": mcpServerJSON()}},
	}}))
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	find := func(name string) client.MCPServer {
		t.Helper()
		l, err := e.c.MCPList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range l.Servers {
			if s.Name == name {
				return s
			}
		}
		t.Fatalf("server %s not listed: %+v", name, l.Servers)
		return client.MCPServer{}
	}

	// Local scope.
	l, _ := e.c.MCPList(ctx, sid)
	if len(l.Servers) != 3 {
		t.Fatalf("servers = %+v (problems %+v)", l.Servers, l.Problems)
	}
	if s := find("mine"); s.Scope != "local" || s.Approval != "not_required" || s.Transport != "stdio" || s.Source != e.path("~/.sxh.json")+" [project: "+e.ws+"]" {
		t.Fatalf("local server = %+v", s)
	}
	if st, err := e.c.MCPRestart(ctx, sid, "old"); err != nil || st.Status != "connected" || st.Transport != "sse" || st.Scope != "local" {
		t.Fatalf("local sse server = %+v, %v", st, err)
	}
	// The user server may already have been tried (needs_auth) or not.
	if s := find("remote"); (s.Auth != "none" && s.Auth != "needs_auth") || s.Transport != "http" {
		t.Fatalf("remote before use = %+v", s)
	}
	if _, err := e.c.MCPAuthenticate(ctx, sid, "mine"); rpcCode(err) != -32602 {
		t.Fatalf("authenticate a stdio server: %v", err)
	}

	// 401: needs_auth, no retry.
	st, err := e.c.MCPRestart(ctx, sid, "remote")
	if err != nil || st.Status != "needs_auth" || st.Auth != "needs_auth" || st.NextRetryAt != "" {
		t.Fatalf("remote unauthenticated = %+v, %v", st, err)
	}

	// Sign in through the loopback redirect.
	start, err := e.c.MCPAuthenticate(ctx, sid, "remote")
	if err != nil {
		t.Fatal(err)
	}
	if start.AuthorizeURL == "" || start.State.Auth != "signing_in" || start.State.AuthURL != start.AuthorizeURL {
		t.Fatalf("authenticate = %+v", start)
	}
	resp, err := http.Get(start.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	waitFor(t, "remote connected after sign-in", func() bool {
		s := find("remote")
		return s.Status == "connected" && s.Auth == "authenticated" && len(s.Tools) == 5
	})

	// Clear: the next connection needs a sign-in again.
	if s, err := e.c.MCPClearAuth(ctx, sid, "remote"); err != nil || s.Auth == "authenticated" {
		t.Fatalf("clear = %+v, %v", s, err)
	}
	if st, _ := e.c.MCPRestart(ctx, sid, "remote"); st.Status != "needs_auth" {
		t.Fatalf("after clear = %+v", st)
	}

	// A pasted redirect URL completes the sign-in.
	if _, err := e.c.MCPCompleteAuth(ctx, sid, "remote", "http://localhost/callback?code=x&state=y"); err == nil {
		t.Fatal("complete_auth without a sign-in in progress must fail")
	}
	start, err = e.c.MCPAuthenticate(ctx, sid, "remote")
	if err != nil {
		t.Fatal(err)
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = noFollow.Get(start.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	s, err := e.c.MCPCompleteAuth(ctx, sid, "remote", resp.Header.Get("Location"))
	if err != nil || s.Status != "connected" || s.Auth != "authenticated" {
		t.Fatalf("complete_auth = %+v, %v", s, err)
	}

	// A refused sign-in is reported on the server.
	if _, err := e.c.MCPClearAuth(ctx, sid, "remote"); err != nil {
		t.Fatal(err)
	}
	as.Deny = true
	start, err = e.c.MCPAuthenticate(ctx, sid, "remote")
	if err != nil {
		t.Fatal(err)
	}
	if resp, err = http.Get(start.AuthorizeURL); err == nil {
		resp.Body.Close()
	}
	waitFor(t, "the refused sign-in reported", func() bool { return find("remote").AuthError != "" })
}
