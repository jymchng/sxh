package extmodule_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// mcpServerOf is the server's row of mcp.list.
func mcpServerOf(e *env, sid, name string) client.MCPServer {
	list, err := e.c.MCPList(context.Background(), sid)
	if err != nil {
		return client.MCPServer{}
	}
	for _, s := range list.Servers {
		if s.Name == name {
			return s
		}
	}
	return client.MCPServer{}
}

// TestMCPAuthenticateTool (PROMPT-17): a remote server that needs a
// sign-in offers Claude Code's mcp__<server>__authenticate and
// mcp__<server>__complete_authentication, deferred behind ToolSearch;
// authenticate answers with the page to open, complete_authentication
// finishes the sign-in with the pasted redirect URL, and the server's
// tools replace the sign-in tools.
func TestMCPAuthenticateTool(t *testing.T) {
	t.Parallel()
	as := mcptest.NewOAuth(mcptest.NewServer().HTTPHandler())
	hs := httptest.NewServer(as)
	t.Cleanup(hs.Close)
	as.Base = hs.URL
	e := newEnv(t, envOpts{interactions: true, configure: func(c *config.Config) {
		c.MCP.ToolSearch = "" // Claude Code's default: deferred
		c.MCP.Servers = map[string]config.MCPServer{"remote": {URL: hs.URL + "/mcp"}}
		allowMCP(c)
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if st, err := e.c.MCPRestart(ctx, sid, "remote"); err != nil || st.Status != "needs_auth" {
		t.Fatalf("remote = %+v, %v", st, err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "s1", Tool: "ToolSearch", Args: json.RawMessage(`{"query":"select:mcp__remote__authenticate,mcp__remote__complete_authentication"}`)},
		fake.ToolCallStep{CallID: "a1", Tool: "mcp__remote__authenticate", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"open the link"}},
	)
	if tr := e.run(e.c, sid, "use remote"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	if names := toolNames(reqs[0]); contains(names, "mcp__remote__authenticate") || !strings.Contains(modelContext(reqs[0]), "\nmcp__remote__authenticate\nmcp__remote__complete_authentication") {
		t.Fatalf("sign-in tools not deferred: %v\n%s", names, modelContext(reqs[0]))
	}
	if names := toolNames(reqs[1]); !contains(names, "mcp__remote__authenticate") || !contains(names, "mcp__remote__complete_authentication") {
		t.Fatalf("sign-in tools not loaded: %v", names)
	}
	res := lastToolResult(reqs[2])
	const head = "Ask the user to open this URL in their browser to authorize the remote MCP server:\n\n"
	if !strings.HasPrefix(res, head) {
		t.Fatalf("authenticate result = %q", res)
	}
	authURL, _, _ := strings.Cut(strings.TrimPrefix(res, head), "\n")
	if want := extmodule.AuthURLText("remote", authURL, false, false, false); res != want && res != extmodule.AuthURLText("remote", authURL, false, true, false) {
		t.Fatalf("authenticate result = %q\nwant %q", res, want)
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	callback, _ := json.Marshal(map[string]string{"callback_url": resp.Header.Get("Location")})
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c0", Tool: "mcp__remote__complete_authentication", Args: json.RawMessage(`{"callback_url":"http://localhost/callback"}`)},
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__remote__complete_authentication", Args: callback},
		fake.TextStep{Chunks: []string{"signed in"}},
	)
	// The URL Claude submits is approved by a person, whatever rule
	// allows the tool (Claude Code 2.1.354, live); the URL without a
	// code is refused before anyone is asked.
	tr := e.submit(sid, "done")
	ap := pendingApproval(t, e, sid)
	if ap.CallID != "c1" || ap.Title != "Tool use" || ap.Reason != extmodule.PastedURLReason || len(ap.GrantOptions) != 1 || ap.GrantOptions[0].Scope != "once" ||
		ap.About == nil || *ap.About != (client.ToolAbout{Name: "remote — Complete Authentication", Description: "Finishes signing in to remote.", DefaultNo: true}) {
		t.Fatalf("approval = %+v (about %+v)", ap, ap.About)
	}
	if _, err := e.c.PermissionApprove(ctx, ap.ID, client.ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(sid, tr.ID)
	reqs = e.d.Fake().Requests()
	n := len(reqs)
	if res := lastToolResult(reqs[n-2]); res != "<tool_use_error>Invalid callback URL: missing authorization code. Ask the user to paste the full redirect URL from their browser's address bar, including the `?code=...&state=...` query string.</tool_use_error>" {
		t.Fatalf("no code = %q", res)
	}
	if res := lastToolResult(reqs[n-1]); res != "Authentication complete for remote. The server's tools should now be available." {
		t.Fatalf("complete = %q", res)
	}
	// Next turn: the server's own tools, no sign-in tools.
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "again")
	reqs = e.d.Fake().Requests()
	ctxText := modelContext(reqs[len(reqs)-1])
	if !strings.Contains(ctxText, "mcp__remote__echo") || !strings.Contains(ctxText, "mcp__remote__authenticate") {
		t.Fatalf("after sign-in, deferred list = %s", ctxText)
	}
}

// TestAuthToolTexts: the sign-in tools' texts are Claude Code 2.1.337's.
func TestAuthToolTexts(t *testing.T) {
	cfg := mcp.ServerConfig{Name: "linear", URL: "https://mcp.linear.app/mcp"}
	if got, want := extmodule.AuthToolDescription(cfg), `The "linear" MCP server (http at https://mcp.linear.app) is installed but requires authentication. Call this tool to start the OAuth flow — you'll receive an authorization URL to share with the user. Once the user completes authorization in their browser, the server's real tools will become available automatically.`; got != want {
		t.Errorf("description = %q", got)
	}
	if got, want := extmodule.CompleteAuthToolDescription("linear"), "Complete an in-progress OAuth flow for the \"linear\" MCP server by submitting the callback URL. Call `mcp__linear__authenticate` first to start the flow and get the authorization URL. After the user authorizes in their browser, the browser is redirected to a `http://localhost:<port>/callback?code=...&state=...` URL — on remote sessions that page fails to load, but the URL in the address bar is still valid. Pass that full URL here as `callback_url`. If the user declines this call, do not retry it. If this session cannot ask them, tell them to finish signing in by running /mcp."; got != want {
		t.Errorf("complete description = %q", got)
	}
	u := "https://auth.example/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A3118%2Fcallback"
	if got, want := extmodule.AuthURLText("linear", u, true, true, false), "A sign-in for linear that started earlier is still in progress, so the link below is that sign-in's link, not a new one. If the user says the sign-in page showed an error before they could approve access, ask them to run /mcp and sign in there instead.\n\nAsk the user to open this URL in their browser to authorize the linear MCP server:\n\n"+u+"\n\nOnce they complete the flow, the server's tools will become available automatically.\n\nThis session is remote, so after authorizing the browser will try to load `http://localhost:3118/callback?code=...` and show a connection error — that's expected. Ask the user to copy the full URL from the browser's address bar and paste it into chat, then call `mcp__linear__complete_authentication` with that URL as `callback_url`."; got != want {
		t.Errorf("remote reused text = %q", got)
	}
	const local = "\n\nIf the browser shows a connection error on the redirect page, ask the user to paste the full URL from the address bar and call `mcp__linear__complete_authentication` with it."
	const noPaste = "\n\nA URL pasted into this conversation cannot finish this sign-in. If the browser shows a connection error on the redirect page, ask the user to run /mcp in this session's terminal, sign in again there, and paste the new redirect URL into the box /mcp shows."
	head := "Ask the user to open this URL in their browser to authorize the linear MCP server:\n\n" + u + "\n\nOnce they complete the flow, the server's tools will become available automatically."
	for _, tc := range []struct {
		remote, noPaste bool
		want            string
	}{{false, false, local}, {false, true, noPaste}, {true, true, noPaste}} {
		if got := extmodule.AuthURLText("linear", u, false, tc.remote, tc.noPaste); got != head+tc.want {
			t.Errorf("remote %v, no paste %v: %q", tc.remote, tc.noPaste, got)
		}
	}
}

// oauthCounted serves a test OAuth server and counts the code exchanges
// (POST /token) it gets.
func oauthCounted(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	as := mcptest.NewOAuth(mcptest.NewServer().HTTPHandler())
	var tokens atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/token") {
			tokens.Add(1)
		}
		as.ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	as.Base = hs.URL
	return hs, &tokens
}

// TestMCPAuthenticateToolBrowser (D354-127, Claude Code 2.1.354, live:
// captures cc-2.1.354/mcp-signin): the browser step alone finishes a
// sign-in the authenticate tool started, in dontAsk mode too: the page
// says so, the code is exchanged at once, nobody is asked and the
// server connects.
func TestMCPAuthenticateToolBrowser(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"default", "dontAsk"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			hs, tokens := oauthCounted(t)
			// All the registered modules: the permission modes are the
			// permissions module's.
			e := fullEnv(t, nil, func(c *config.Config) {
				c.MCP.ToolSearch = "false" // the sign-in tools are loaded at once
				c.MCP.Servers = map[string]config.MCPServer{"remote": {URL: hs.URL + "/mcp"}}
				allowMCP(c)
			})
			ctx := context.Background()
			var caps struct {
				Features []string `json:"features"`
			}
			if err := e.c.Do(ctx, "runtime.capabilities", map[string]any{}, &caps); err != nil || contains(caps.Features, "mcp_sign_in_confirm") {
				t.Fatalf("mcp_sign_in_confirm still advertised: %v", err)
			}
			sid := e.session(e.c, "admin")
			if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": mode}, nil); err != nil {
				t.Fatal(err)
			}
			if st, err := e.c.MCPRestart(ctx, sid, "remote"); err != nil || st.Status != "needs_auth" {
				t.Fatalf("remote = %+v, %v", st, err)
			}
			e.d.Fake().SetSteps(
				fake.ToolCallStep{CallID: "a1", Tool: "mcp__remote__authenticate", Args: json.RawMessage(`{}`)},
				fake.TextStep{Chunks: []string{"open the link"}},
			)
			e.run(e.c, sid, "use remote")
			reqs := e.d.Fake().Requests()
			res := lastToolResult(reqs[len(reqs)-1])
			const head = "Ask the user to open this URL in their browser to authorize the remote MCP server:\n\n"
			authURL, _, _ := strings.Cut(strings.TrimPrefix(res, head), "\n")
			noPaste := mode == "dontAsk"
			if res != extmodule.AuthURLText("remote", authURL, false, false, noPaste) && res != extmodule.AuthURLText("remote", authURL, false, true, noPaste) {
				t.Fatalf("authenticate result = %q", res)
			}
			if noPaste {
				// Nobody can approve a pasted URL there.
				e.d.Fake().SetSteps(
					fake.ToolCallStep{CallID: "c1", Tool: "mcp__remote__complete_authentication", Args: json.RawMessage(`{"callback_url":"http://localhost/callback?code=a&state=b"}`)},
					fake.TextStep{Chunks: []string{"told"}},
				)
				e.run(e.c, sid, "pasted")
				reqs := e.d.Fake().Requests()
				if res := lastToolResult(reqs[len(reqs)-1]); res != "<tool_use_error>"+extmodule.PasteRefusedText+"</tool_use_error>" {
					t.Fatalf("complete = %q", res)
				}
			}
			resp, err := http.Get(authURL)
			if err != nil {
				t.Fatal(err)
			}
			page, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if !strings.Contains(string(page), "<h1>Authentication successful</h1><p>You can close this tab and return to sxh.</p>") {
				t.Fatalf("redirect page = %s", page)
			}
			waitFor(t, "the server to connect", func() bool { return mcpServerOf(e, sid, "remote").Status == "connected" })
			if tokens.Load() != 1 {
				t.Fatalf("%d code exchanges", tokens.Load())
			}
			list, err := e.c.InteractionList(ctx, client.InteractionListOptions{SessionID: sid})
			if err != nil || len(list) != 0 {
				t.Fatalf("the person was asked: %+v, %v", list, err)
			}
		})
	}
}

// TestMCPCompleteAuthenticationAsks (Claude Code 2.1.354, live): a
// pasted redirect URL is approved by a person even in
// bypassPermissions, and a URL of another sign-in is refused without
// asking; after a No nothing is exchanged.
func TestMCPCompleteAuthenticationAsks(t *testing.T) {
	t.Parallel()
	hs, tokens := oauthCounted(t)
	e := fullEnv(t, nil, func(c *config.Config) {
		c.MCP.ToolSearch = "false"
		c.MCP.Servers = map[string]config.MCPServer{"remote": {URL: hs.URL + "/mcp"}}
		allowMCP(c)
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": "bypassPermissions"}, nil); err != nil {
		t.Fatal(err)
	}
	if st, err := e.c.MCPRestart(ctx, sid, "remote"); err != nil || st.Status != "needs_auth" {
		t.Fatalf("remote = %+v, %v", st, err)
	}
	complete := func(id, url string) fake.ToolCallStep {
		args, _ := json.Marshal(map[string]string{"callback_url": url})
		return fake.ToolCallStep{CallID: id, Tool: "mcp__remote__complete_authentication", Args: args}
	}
	e.d.Fake().SetSteps(complete("c0", "http://localhost/callback?code=a&state=b"),
		fake.ToolCallStep{CallID: "a1", Tool: "mcp__remote__authenticate", Args: json.RawMessage(`{}`)},
		complete("c1", "http://localhost/callback?code=a&state=b"),
		fake.TextStep{Chunks: []string{"open the link"}})
	e.run(e.c, sid, "use remote")
	reqs := e.d.Fake().Requests()
	n := len(reqs)
	if res := lastToolResult(reqs[n-3]); !strings.HasPrefix(res, "<tool_use_error>No OAuth flow is in progress for remote; it may have timed out.") {
		t.Fatalf("no sign-in = %q", res)
	}
	if res := lastToolResult(reqs[n-1]); !strings.HasPrefix(res, "<tool_use_error>That callback URL belongs to a different sign-in attempt for remote ") {
		t.Fatalf("another state = %q", res)
	}
	_, rest, _ := strings.Cut(lastToolResult(reqs[n-2]), "MCP server:\n\n")
	authURL, _, _ := strings.Cut(rest, "\n")
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	e.d.Fake().SetSteps(complete("c2", resp.Header.Get("Location")), fake.TextStep{Chunks: []string{"ok"}})
	tr := e.submit(sid, "pasted")
	ap := pendingApproval(t, e, sid)
	if ap.About == nil || !ap.About.DefaultNo {
		t.Fatalf("approval = %+v", ap)
	}
	if _, err := e.c.PermissionDeny(ctx, ap.ID, "not mine"); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(sid, tr.ID)
	if st := mcpServerOf(e, sid, "remote"); st.Status == "connected" || tokens.Load() != 0 {
		t.Fatalf("after No: %s, %d code exchanges", st.Status, tokens.Load())
	}
}

// TestMCPSignInToolsPrintMode: print mode (sxh -p) is not offered the
// sign-in tools (Claude Code 2.1.352 to 2.1.354, live).
func TestMCPSignInToolsPrintMode(t *testing.T) {
	t.Parallel()
	hs, _ := oauthCounted(t)
	e := fullEnv(t, nil, func(c *config.Config) {
		c.MCP.ToolSearch = "false"
		c.MCP.Servers = map[string]config.MCPServer{"remote": {URL: hs.URL + "/mcp"}}
		allowMCP(c)
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if st, err := e.c.MCPRestart(ctx, sid, "remote"); err != nil || st.Status != "needs_auth" {
		t.Fatalf("remote = %+v, %v", st, err)
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "mcp_non_interactive": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "use remote")
	reqs := e.d.Fake().Requests()
	if names := toolNames(reqs[len(reqs)-1]); contains(names, "mcp__remote__authenticate") || contains(names, "mcp__remote__complete_authentication") {
		t.Fatalf("print mode offers the sign-in tools: %v", names)
	}
}
