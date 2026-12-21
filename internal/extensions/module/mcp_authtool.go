package extmodule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/interactions"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// The sign-in tools of an MCP server that needs OAuth (Claude Code
// 2.1.337's auth stubs, isAuthStub): mcp__<server>__authenticate starts
// the sign-in and answers with the page the user opens;
// mcp__<server>__complete_authentication finishes it with the URL the
// browser was sent to, when the redirect page did not load. They stand
// for the server's tools while it waits for a sign-in, are MCP tools
// (deferred behind ToolSearch like the others) and need no permission.
// The texts are Claude Code's.

// Claude Code's tool names (JCe, Gan).
const (
	authToolName     = "authenticate"
	completeToolName = "complete_authentication"
	// signInReuse is how long a sign-in in progress is handed out again
	// rather than replaced (Claude Code's 180 s).
	signInReuse = 180 * time.Second
)

// emptyObjectSchema and callbackSchema are the tools' input schemas.
var (
	emptyObjectSchema = json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{},"additionalProperties":false}`)
	callbackSchema    = json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"callback_url":{"description":"The full callback URL from the browser address bar after authorizing, e.g. http://localhost:<port>/callback?code=...&state=...","type":"string"}},"required":["callback_url"],"additionalProperties":false}`)
)

// authTools are the sign-in tools of a server waiting for one.
func (m *Module) authTools(ws string, cfg mcp.ServerConfig) []tools.Tool {
	return []tools.Tool{
		&mcpAuthTool{m: m, workspace: ws, cfg: cfg},
		&mcpCompleteAuthTool{m: m, workspace: ws, cfg: cfg},
	}
}

// serverDisplayName is Claude Code's _r: the name, URL-decoded.
func serverDisplayName(name string) string {
	if d, err := url.PathUnescape(name); err == nil {
		return d
	}
	return name
}

// AuthToolDescription is the authenticate tool's description: the
// transport, with the origin of a remote server's URL.
func AuthToolDescription(cfg mcp.ServerConfig) string {
	transport := cfg.Type
	if transport == "" {
		transport = cfg.Transport()
	}
	where := transport
	if u, err := url.Parse(cfg.URL); err == nil && u.Scheme != "" && u.Host != "" {
		if origin := u.Scheme + "://" + u.Host; origin != transport {
			where = transport + " at " + clipText(origin, 256)
		}
	}
	return fmt.Sprintf("The %q MCP server (%s) is installed but requires authentication. ", serverDisplayName(cfg.Name), where) +
		"Call this tool to start the OAuth flow — you'll receive an authorization URL to share with the user. " +
		"Once the user completes authorization in their browser, the server's real tools will become available automatically."
}

// CompleteAuthToolDescription is the complete_authentication tool's
// description.
func CompleteAuthToolDescription(name string) string {
	return fmt.Sprintf("Complete an in-progress OAuth flow for the %q MCP server by submitting the callback URL. Call `%s` first to start the flow and get the authorization URL. ", serverDisplayName(name), MCPName(name, authToolName)) +
		"After the user authorizes in their browser, the browser is redirected to a `http://localhost:<port>/callback?code=...&state=...` URL — " +
		"on remote sessions that page fails to load, but the URL in the address bar is still valid. Pass that full URL here as `callback_url`. If the user declines this call, do not retry it. If this session cannot ask them, tell them to finish signing in by running /mcp."
}

// remoteSession is Claude Code's Se: an SSH or remote session, where the
// redirect page cannot load.
func remoteSession() bool {
	for _, k := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return envx.Get("CLAUDE_CODE_REMOTE") != ""
}

// redirectURI is the redirect URI of an authorization URL (Claude Code's
// ye).
func redirectURI(authURL string) string {
	if u, err := url.Parse(authURL); err == nil {
		if r := u.Query().Get("redirect_uri"); r != "" {
			return r
		}
	}
	return "http://localhost:<port>/callback"
}

// AuthURLText is the authenticate tool's answer with the page to open
// (Claude Code's B; 2.1.353 adds the question that confirms the sign-in
// after the browser step).
func AuthURLText(name, authURL string, reused, remote bool) string {
	display := serverDisplayName(name)
	prefix := ""
	if reused {
		prefix = "A sign-in for " + display + " that started earlier is still in progress, so the link below is that sign-in's link, not a new one. If the user says the sign-in page showed an error before they could approve access, ask them to run /mcp and sign in there instead.\n\n"
	}
	complete := MCPName(name, completeToolName)
	var tail string
	if remote {
		tail = "\n\nThis session is remote, so after authorizing the browser will try to load `" + redirectURI(authURL) + "?code=...` and show a connection error — that's expected. Ask the user to copy the full URL from the browser's address bar and paste it into chat, then call `" + complete + "` with that URL as `callback_url`."
	} else {
		tail = "\n\nIf the browser shows a connection error on the redirect page, ask the user to paste the full URL from the address bar and call `" + complete + "` with it."
	}
	const question = " and answer the question sxh then shows"
	return prefix + "Ask the user to open this URL in their browser to authorize the " + display + " MCP server:\n\n" + authURL +
		"\n\nOnce they complete the flow" + question + ", the server's tools will become available automatically." + tail
}

// The confirmation of a sign-in that Claude started (Claude Code
// 2.1.353, D353-98; live, docs/cc-parity/captures/cc-2.1.353/mcp-signin-confirm):
// after the browser step of a sign-in started by the authenticate tool,
// the person is asked to confirm it, with No selected, and the
// authorization code is exchanged only after a Yes. A link that Claude
// hands out can come from text Claude read, so a sign-in the person did
// not mean to make must not connect a server to someone else's account.
// A No (Escape is one) is kept for the session: the tool starts no other
// sign-in there, and /mcp is where the person signs in. A session that
// cannot ask starts no sign-in at all. A sign-in started in /mcp is the
// person's own and is not confirmed.
//
// The texts are Claude Code 2.1.353's ("Claude Code" reads "sxh",
// "claude mcp login" reads "sxh mcp login"). The question travels as an
// elicitation of the authenticate tool; the terminal draws it as Claude
// Code's permission card (internal/tui/dialogs/signin_confirm.go).
const (
	// signInAnswerTime is how long the question waits (Claude Code:
	// "It closes after 5 minutes.").
	signInAnswerTime = 5 * time.Minute
	// SignInUnansweredText ends a sign-in whose question got no answer
	// (from the string table; not captured).
	SignInUnansweredText = "The sign-in stopped because nobody answered the question in sxh within 5 minutes."
)

// Errors that end a sign-in at its confirmation.
var (
	errSignInDeclined   = errors.New("the sign-in didn't finish: it was turned down in the session that started it")
	errSignInUnanswered = errors.New(SignInUnansweredText)
)

// SignInQuestion is the question's paragraph.
func SignInQuestion(server string) string {
	d := serverDisplayName(server)
	return "Finish signing in to " + d + "? Choose Yes only if you just signed in to " + d + " in your browser and it then said “Return to sxh”. If you didn't sign in, or it showed an error, choose No, because someone else may be trying to connect " + d + " to their account."
}

// SignInDeclinedText is what Claude is told once the person answered No.
func SignInDeclinedText(server string) string {
	return "The user turned down signing in to " + serverDisplayName(server) + " in this session. Don't start another sign-in. If they want to sign in, ask them to run /mcp in this session's terminal."
}

// SignInWaitingText is what Claude is told while the question is open
// (composed from the string table; not captured).
func SignInWaitingText(server string) string {
	return "The sign-in for " + serverDisplayName(server) + " is waiting for the user's answer in sxh. Ask them to answer the question there, and do not start another sign-in."
}

// SignInCannotAskText is the tool's answer in a session that cannot ask
// (live with --permission-mode dontAsk): no sign-in is started.
func SignInCannotAskText(server string) string {
	d := serverDisplayName(server)
	return "This session can't finish a sign-in for " + d + ". Ask the user to run /mcp in this session's terminal, or `sxh mcp login " + d + "` in their own terminal, and sign in there."
}

// serverOrigin is the origin of a server's URL (the card's "server:").
func serverOrigin(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return raw
}

// toolSignIns is the confirmation state of the sign-ins the tools
// started: the sessions that answered No for a server, and the
// questions that are open.
type toolSignIns struct {
	mu       sync.Mutex
	declined map[string]bool
	asking   map[string]bool
}

// toolSignInsOf holds each module's state (the Module type is not this
// file's).
var toolSignInsOf sync.Map // *Module → *toolSignIns

func (m *Module) toolSignIns() *toolSignIns {
	v, _ := toolSignInsOf.LoadOrStore(m, &toolSignIns{declined: map[string]bool{}, asking: map[string]bool{}})
	return v.(*toolSignIns)
}

func (s *toolSignIns) get(set map[string]bool, sessionID, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return set[sessionID+"\x00"+name]
}

func (s *toolSignIns) set(set map[string]bool, sessionID, name string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on {
		set[sessionID+"\x00"+name] = true
	} else {
		delete(set, sessionID+"\x00"+name)
	}
}

// canConfirmSignIn reports whether the session has someone to ask.
func (m *Module) canConfirmSignIn(ctx context.Context, sessionID string) bool {
	if m.interactionsModule() == nil || sessionID == "" {
		return false
	}
	if m.app.Unattended(ctx, sessionID) || m.app.DenyInsteadOfPrompting(ctx, sessionID) {
		return false
	}
	nonInteractive, _, _ := m.headlessOf(ctx, sessionID)
	return !nonInteractive
}

// confirmSignIn asks the person of the session to confirm the sign-in
// to name whose browser step just ended. nil is a Yes; a No and a
// cancelled question (Escape) are kept for the session.
func (m *Module) confirmSignIn(ctx context.Context, sessionID, name, serverURL string) error {
	st := m.toolSignIns()
	if !m.canConfirmSignIn(ctx, sessionID) {
		return errSignInDeclined
	}
	st.set(st.asking, sessionID, name, true)
	defer st.set(st.asking, sessionID, name, false)
	actx, cancel := context.WithTimeout(ctx, signInAnswerTime)
	defer cancel()
	// The request belongs to the authenticate tool: clients that know
	// it draw Claude Code's card (Yes / No, No selected); the others
	// the usual form with Accept and Decline. The schema's title
	// carries the server's origin, the card's "server:" row.
	schema, _ := json.Marshal(map[string]any{"type": "object", "properties": map[string]any{}, "title": serverOrigin(serverURL)})
	out, err := m.interactionsModule().Elicit(actx, interactions.ElicitRequest{
		SessionID: sessionID, Server: name, Tool: MCPName(name, authToolName),
		Message: SignInQuestion(name), RequestedSchema: schema,
	})
	switch {
	case err == nil && out["action"] == interactions.ActionAccept:
		return nil
	case actx.Err() != nil && ctx.Err() == nil:
		return errSignInUnanswered
	}
	st.set(st.declined, sessionID, name, true)
	return errSignInDeclined
}

// startToolSignIn is startSignIn for a sign-in the authenticate tool
// starts in a session: the code is exchanged, the grant saved and the
// server connected only once the person confirmed the sign-in
// (confirmSignIn). A sign-in in progress that started less than
// signInReuse ago is returned as is.
func (m *Module) startToolSignIn(ctx context.Context, sessionID, ws, name, serverURL string) (*signIn, bool, error) {
	k := authKey(ws, name)
	m.auth.mu.Lock()
	old := m.auth.pending[k]
	m.auth.mu.Unlock()
	if old != nil && time.Since(old.started) < signInReuse {
		return old, true, nil
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	flow, err := m.pool.Authenticate(sctx, ws, name)
	cancel()
	if err != nil {
		return nil, false, err
	}
	flow.Confirm = func(ctx context.Context) error { return m.confirmSignIn(ctx, sessionID, name, serverURL) }
	wctx, wcancel := context.WithTimeout(context.Background(), signInTimeout)
	si := &signIn{flow: flow, cancel: wcancel, done: make(chan struct{}), started: time.Now()}
	m.auth.mu.Lock()
	if m.auth.pending == nil {
		m.auth.pending, m.auth.failed = map[string]*signIn{}, map[string]string{}
	}
	if old := m.auth.pending[k]; old != nil {
		old.cancel()
	}
	m.auth.pending[k] = si
	delete(m.auth.failed, k)
	m.auth.mu.Unlock()

	go func() {
		defer close(si.done)
		defer wcancel()
		tok, err := flow.Wait(wctx) // asks flow.Confirm before the exchange
		if err == nil {
			_, err = m.pool.SaveGrant(wctx, ws, name, tok)
			if mcp.IsAuthRequired(err) {
				err = nil // stored; the server's own refusal shows in its state
			}
		}
		si.err = err
		m.auth.mu.Lock()
		if m.auth.pending[k] == si {
			delete(m.auth.pending, k)
			if err != nil {
				m.auth.failed[k] = err.Error()
			}
		}
		m.auth.mu.Unlock()
		if st, ok := m.pool.State(ws, name); ok {
			m.onMCPChange(st)
		}
	}()
	if st, ok := m.pool.State(ws, name); ok {
		m.onMCPChange(st)
	}
	return si, false, nil
}

// mcpAuthTool is mcp__<server>__authenticate.
type mcpAuthTool struct {
	m         *Module
	workspace string
	cfg       mcp.ServerConfig
}

func (t *mcpAuthTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        MCPName(t.cfg.Name, authToolName),
		Description: AuthToolDescription(t.cfg),
		InputSchema: emptyObjectSchema,
		// Claude Code's checkPermissions allows it.
		Effects: []tools.Effect{tools.EffectRead},
	}
}

// Summary implements tools.Summarizer (Claude Code's
// renderToolUseMessage).
func (t *mcpAuthTool) Summary(json.RawMessage) string {
	return "Authenticate " + t.cfg.Name + " MCP server"
}

func (t *mcpAuthTool) Execute(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	name, display := t.cfg.Name, serverDisplayName(t.cfg.Name)
	text := func(status, msg string) (tools.Result, error) {
		return tools.Result{Output: msg, Data: map[string]any{"status": status, "server": name}}, nil
	}
	sessionID := ""
	if cc, ok := tools.CallFrom(ctx); ok {
		sessionID = cc.SessionID
	}
	snap, e, err := t.m.serverOf(ctx, sessionID, name, false)
	if err == nil {
		switch e.gate {
		case "disabled":
			return text("error", "MCP server "+display+" is disabled. Ask the user to enable it in /mcp before authenticating.")
		case "pending_approval", "denied":
			return text("error", projectNotApproved(name)+". Ask the user to approve it; do not retry until they have.")
		}
		if !e.cfg.IsHTTP() || e.cfg.IsWS() {
			return text("unsupported", fmt.Sprintf("Server %q uses %s transport which does not support OAuth from this tool. Ask the user to run /mcp and authenticate manually.", display, e.cfg.Transport()))
		}
		if t.m.tokenStore() == nil {
			err = errors.New("OAuth needs a daemon data directory to keep the grant")
		}
	}
	if err != nil {
		return text("error", "Failed to start OAuth flow for "+display+": "+err.Error()+". Ask the user to run /mcp and authenticate manually.")
	}
	// Claude Code 2.1.353: a No to the question that confirms a sign-in
	// holds for the session, and an open question is the one to answer.
	st := t.m.toolSignIns()
	switch {
	case st.get(st.declined, sessionID, name):
		return text("error", SignInDeclinedText(name))
	case st.get(st.asking, sessionID, name):
		return text("error", SignInWaitingText(name))
	}
	if !t.m.canConfirmSignIn(ctx, sessionID) {
		return text("error", SignInCannotAskText(name))
	}
	t.m.pool.Register(snap.key, e.cfg)
	si, reused, err := t.m.startToolSignIn(ctx, sessionID, snap.key, name, e.cfg.URL)
	if err != nil {
		return text("error", "Failed to start OAuth flow for "+display+": "+err.Error()+". Ask the user to run /mcp and authenticate manually.")
	}
	res, _ := text("auth_url", AuthURLText(name, si.flow.AuthorizeURL, reused, remoteSession()))
	res.Data["authUrl"] = si.flow.AuthorizeURL
	return res, nil
}

// projectNotApproved is Claude Code's jli.
func projectNotApproved(name string) string {
	return fmt.Sprintf("%q is a project-scope MCP server (.mcp.json) that is not approved for this project — approve it via /mcp first, then authenticate or reconnect it", serverDisplayName(name))
}

// mcpCompleteAuthTool is mcp__<server>__complete_authentication.
type mcpCompleteAuthTool struct {
	m         *Module
	workspace string
	cfg       mcp.ServerConfig
}

func (t *mcpCompleteAuthTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        MCPName(t.cfg.Name, completeToolName),
		Description: CompleteAuthToolDescription(t.cfg.Name),
		InputSchema: callbackSchema,
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

// Summary implements tools.Summarizer.
func (t *mcpCompleteAuthTool) Summary(json.RawMessage) string {
	return "Complete authentication for " + t.cfg.Name + " MCP server"
}

// hasCodeOrError is Claude Code's q: the URL parses and carries a code
// or an error.
func hasCodeOrError(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	q := u.Query()
	return q.Get("code") != "" || q.Get("error") != ""
}

func (t *mcpCompleteAuthTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	name, display := t.cfg.Name, serverDisplayName(t.cfg.Name)
	auth := MCPName(name, authToolName)
	text := func(status, msg string) (tools.Result, error) {
		return tools.Result{Output: msg, Data: map[string]any{"status": status, "server": name}}, nil
	}
	var a struct {
		CallbackURL string `json:"callback_url"`
	}
	_ = json.Unmarshal(input, &a)
	ws := t.workspace
	if cc, ok := tools.CallFrom(ctx); ok && cc.SessionID != "" {
		if snap, _, err := t.m.serverOf(ctx, cc.SessionID, name, false); err == nil {
			ws = snap.key
		}
	}
	t.m.auth.mu.Lock()
	si := t.m.auth.pending[authKey(ws, name)]
	t.m.auth.mu.Unlock()
	if si == nil {
		return text("error", "No OAuth flow is in progress for "+display+"; it may have timed out. Call `"+auth+"` to start a new one, then, once the user has approved it, ask them for the full URL in their browser's address bar.")
	}
	if !hasCodeOrError(a.CallbackURL) {
		return text("error", "Invalid callback URL: missing authorization code. Ask the user to paste the full redirect URL from their browser's address bar, including the `?code=...&state=...` query string.")
	}
	if err := si.flow.Complete(a.CallbackURL); err != nil {
		return text("error", "That callback URL belongs to a different sign-in attempt for "+display+" (its state does not match the flow in progress), or carries no authorization code. The current flow is still waiting: ask the user for the URL from the page this sign-in opened, then retry.")
	}
	select {
	case <-si.done:
	case <-ctx.Done():
		return tools.Result{}, ctx.Err()
	}
	switch {
	case si.err == nil:
		return text("success", "Authentication complete for "+display+". The server's tools should now be available.")
	case errors.Is(si.err, errSignInDeclined):
		return text("error", SignInDeclinedText(name))
	case errors.Is(si.err, errSignInUnanswered):
		return text("error", si.err.Error())
	case errors.Is(si.err, context.Canceled):
		return text("error", "The OAuth flow for "+display+" was cancelled (a newer attempt may have superseded it). Call `"+auth+"` again to restart.")
	}
	return text("error", "Authentication failed for "+display+": "+si.err.Error())
}
