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
	"github.com/sxh-io/sxh/internal/interactions"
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
	// Claude Code 2.1.353: the sign-in is confirmed by the person
	// before anything is connected (TestMCPAuthenticateToolConfirm).
	tr := e.submit(sid, "done")
	in := e.pendingElicitation(sid)
	if _, err := e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "accept"}, ""); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(sid, tr.ID)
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
	if got, want := extmodule.AuthURLText("linear", u, true, true), "A sign-in for linear that started earlier is still in progress, so the link below is that sign-in's link, not a new one. If the user says the sign-in page showed an error before they could approve access, ask them to run /mcp and sign in there instead.\n\nAsk the user to open this URL in their browser to authorize the linear MCP server:\n\n"+u+"\n\nOnce they complete the flow and answer the question sxh then shows, the server's tools will become available automatically.\n\nThis session is remote, so after authorizing the browser will try to load `http://localhost:3118/callback?code=...` and show a connection error — that's expected. Ask the user to copy the full URL from the browser's address bar and paste it into chat, then call `mcp__linear__complete_authentication` with that URL as `callback_url`."; got != want {
		t.Errorf("remote reused text = %q", got)
	}
	// Claude Code 2.1.353 (D353-98): a session that can ask is told of
	// the question; the question's and the outcomes' texts.
	if got, want := extmodule.AuthURLText("linear", u, false, false), "Ask the user to open this URL in their browser to authorize the linear MCP server:\n\n"+u+"\n\nOnce they complete the flow and answer the question sxh then shows, the server's tools will become available automatically.\n\nIf the browser shows a connection error on the redirect page, ask the user to paste the full URL from the address bar and call `mcp__linear__complete_authentication` with it."; got != want {
		t.Errorf("asking text = %q", got)
	}
	for got, want := range map[string]string{
		extmodule.SignInQuestion("linear"):      "Finish signing in to linear? Choose Yes only if you just signed in to linear in your browser and it then said “Return to sxh”. If you didn't sign in, or it showed an error, choose No, because someone else may be trying to connect linear to their account.",
		extmodule.SignInDeclinedText("linear"):  "The user turned down signing in to linear in this session. Don't start another sign-in. If they want to sign in, ask them to run /mcp in this session's terminal.",
		extmodule.SignInWaitingText("linear"):   "The sign-in for linear is waiting for the user's answer in sxh. Ask them to answer the question there, and do not start another sign-in.",
		extmodule.SignInCannotAskText("linear"): "This session can't finish a sign-in for linear. Ask the user to run /mcp in this session's terminal, or `sxh mcp login linear` in their own terminal, and sign in there.",
		extmodule.SignInUnansweredText:          "The sign-in stopped because nobody answered the question in sxh within 5 minutes.",
	} {
		if got != want {
			t.Errorf("text = %q, want %q", got, want)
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

// TestMCPAuthenticateToolConfirm (D353-98, Claude Code 2.1.353, live:
// captures cc-2.1.353/mcp-signin-confirm): after the browser step of a
// sign-in started by the authenticate tool the browser is told to
// answer the question, and the code is exchanged only after the
// person's Yes. A No, and Escape, are kept for the session: the tool
// starts no other sign-in there.
func TestMCPAuthenticateToolConfirm(t *testing.T) {
	t.Parallel()
	hs, tokens := oauthCounted(t)
	e := newEnv(t, envOpts{interactions: true, configure: func(c *config.Config) {
		c.MCP.ToolSearch = "false" // the sign-in tools are loaded at once
		c.MCP.Servers = map[string]config.MCPServer{"remote": {URL: hs.URL + "/mcp"}}
		allowMCP(c)
	}})
	ctx := context.Background()
	var caps struct {
		Features []string `json:"features"`
	}
	if err := e.c.Do(ctx, "runtime.capabilities", map[string]any{}, &caps); err != nil || !contains(caps.Features, "mcp_sign_in_confirm") {
		t.Fatalf("mcp_sign_in_confirm not advertised: %v, %v", caps.Features, err)
	}
	call := func(sid, prompt string) string {
		t.Helper()
		e.d.Fake().SetSteps(
			fake.ToolCallStep{CallID: "a-" + prompt, Tool: "mcp__remote__authenticate", Args: json.RawMessage(`{}`)},
			fake.TextStep{Chunks: []string{"ok"}},
		)
		if tr := e.run(e.c, sid, prompt); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
		}
		reqs := e.d.Fake().Requests()
		return lastToolResult(reqs[len(reqs)-1])
	}
	// signIn runs authenticate, follows the link as a browser does (the
	// redirect reaches sxh-daemon's listener) and returns the question.
	signIn := func(sid string) client.Interaction {
		t.Helper()
		res := call(sid, "start")
		const head = "Ask the user to open this URL in their browser to authorize the remote MCP server:\n\n"
		if !strings.HasPrefix(res, head) || !strings.Contains(res, "\n\nOnce they complete the flow and answer the question sxh then shows, the server's tools will become available automatically.") {
			t.Fatalf("authenticate result = %q", res)
		}
		authURL, _, _ := strings.Cut(strings.TrimPrefix(res, head), "\n")
		resp, err := http.Get(authURL)
		if err != nil {
			t.Fatal(err)
		}
		page, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(string(page), "<title>sxh</title></head><body><h1>Return to sxh</h1><p>Answer the question there now to finish signing in. It closes after 5 minutes.</p>") {
			t.Fatalf("redirect page = %s", page)
		}
		in := e.pendingElicitation(sid)
		var p struct {
			Server, Message, Tool, Mode, Purpose string
			Schema                               struct{ Title string } `json:"requested_schema"`
		}
		_ = json.Unmarshal(in.Payload, &p)
		if p.Server != "remote" || p.Tool != "mcp__remote__authenticate" || p.Mode != "form" || p.Purpose != interactions.PurposeSignInConfirm || p.Schema.Title != hs.URL || p.Message != extmodule.SignInQuestion("remote") {
			t.Fatalf("question = %+v", p)
		}
		return in
	}
	const turnedDown = "The user turned down signing in to remote in this session. Don't start another sign-in. If they want to sign in, ask them to run /mcp in this session's terminal."
	for _, how := range []string{"no", "escape"} {
		sid := e.session(e.c, "admin")
		if st, err := e.c.MCPRestart(ctx, sid, "remote"); err != nil || st.Status != "needs_auth" {
			t.Fatalf("remote = %+v, %v", st, err)
		}
		in := signIn(sid)
		// While the question is open nothing is exchanged, and the tool
		// points to it instead of starting another sign-in.
		if res := call(sid, "again"); res != "The sign-in for remote is waiting for the user's answer in sxh. Ask them to answer the question there, and do not start another sign-in." {
			t.Fatalf("%s: while asking = %q", how, res)
		}
		var err error
		if how == "no" {
			_, err = e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "decline"}, "")
		} else {
			_, err = e.c.InteractionCancel(ctx, in.ID, "user cancelled")
		}
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the sign-in to stop", func() bool { return mcpServerOf(e, sid, "remote").AuthError != "" })
		if res := call(sid, "once more"); res != turnedDown {
			t.Fatalf("%s: after the answer = %q", how, res)
		}
		if st := mcpServerOf(e, sid, "remote"); st.Status == "connected" || tokens.Load() != 0 {
			t.Fatalf("%s: status %s, %d code exchanges", how, st.Status, tokens.Load())
		}
	}

	// Another session: Yes exchanges the code and connects the server.
	sid := e.session(e.c, "admin")
	in := signIn(sid)
	if _, err := e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "accept"}, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the server to connect", func() bool { return mcpServerOf(e, sid, "remote").Status == "connected" })
	if tokens.Load() != 1 {
		t.Fatalf("%d code exchanges after a Yes", tokens.Load())
	}
}

// TestMCPAuthenticateToolCannotAsk (live with --permission-mode
// dontAsk): a session that cannot ask starts no sign-in; the tool sends
// the person to /mcp or `sxh mcp login`.
func TestMCPAuthenticateToolCannotAsk(t *testing.T) {
	t.Parallel()
	hs, tokens := oauthCounted(t)
	// All the registered modules: the permission modes are the
	// permissions module's.
	e := fullEnv(t, nil, func(c *config.Config) {
		c.MCP.ToolSearch = "false"
		c.MCP.Servers = map[string]config.MCPServer{"remote": {URL: hs.URL + "/mcp"}}
		allowMCP(c)
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	// Claude Code 2.1.353 live with --permission-mode dontAsk.
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": "dontAsk"}, nil); err != nil {
		t.Fatal(err)
	}
	if st, err := e.c.MCPRestart(ctx, sid, "remote"); err != nil || st.Status != "needs_auth" {
		t.Fatalf("remote = %+v, %v", st, err)
	}
	for range 2 {
		e.d.Fake().SetSteps(
			fake.ToolCallStep{CallID: "a1", Tool: "mcp__remote__authenticate", Args: json.RawMessage(`{}`)},
			fake.TextStep{Chunks: []string{"told"}},
		)
		e.run(e.c, sid, "use remote")
		reqs := e.d.Fake().Requests()
		if res := lastToolResult(reqs[len(reqs)-1]); res != "This session can't finish a sign-in for remote. Ask the user to run /mcp in this session's terminal, or `sxh mcp login remote` in their own terminal, and sign in there." {
			t.Fatalf("authenticate result = %q", res)
		}
	}
	if st := mcpServerOf(e, sid, "remote"); st.Auth == "signing_in" || st.AuthURL != "" || tokens.Load() != 0 {
		t.Fatalf("a sign-in was started: %+v", st)
	}
	// Print mode (sxh -p): the sign-in tools are not offered at all
	// (Claude Code 2.1.352 and 2.1.353, live).
	ps := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": ps, "mcp_non_interactive": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, ps, "use remote")
	reqs := e.d.Fake().Requests()
	if names := toolNames(reqs[len(reqs)-1]); contains(names, "mcp__remote__authenticate") || contains(names, "mcp__remote__complete_authentication") {
		t.Fatalf("print mode offers the sign-in tools: %v", names)
	}
}
