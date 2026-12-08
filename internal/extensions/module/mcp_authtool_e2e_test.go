package extmodule_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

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
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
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
	if want := extmodule.AuthURLText("remote", authURL, false, false); res != want && res != extmodule.AuthURLText("remote", authURL, false, true) {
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
	if tr := e.run(e.c, sid, "done"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs = e.d.Fake().Requests()
	n := len(reqs)
	if res := lastToolResult(reqs[n-2]); res != "Invalid callback URL: missing authorization code. Ask the user to paste the full redirect URL from their browser's address bar, including the `?code=...&state=...` query string." {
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
	if got, want := extmodule.AuthURLText("linear", u, true, true), "A sign-in for linear that started earlier is still in progress, so the link below is that sign-in's link, not a new one. If the user says the sign-in page showed an error before they could approve access, ask them to run /mcp and sign in there instead.\n\nAsk the user to open this URL in their browser to authorize the linear MCP server:\n\n"+u+"\n\nOnce they complete the flow, the server's tools will become available automatically.\n\nThis session is remote, so after authorizing the browser will try to load `http://localhost:3118/callback?code=...` and show a connection error — that's expected. Ask the user to copy the full URL from the browser's address bar and paste it into chat, then call `mcp__linear__complete_authentication` with that URL as `callback_url`."; got != want {
		t.Errorf("remote reused text = %q", got)
	}
}
