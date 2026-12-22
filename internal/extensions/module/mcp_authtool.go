package extmodule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/tools"
)

// The sign-in tools of an MCP server that needs OAuth (Claude Code
// 2.1.337's auth stubs, isAuthStub): mcp__<server>__authenticate starts
// the sign-in and answers with the page the user opens;
// mcp__<server>__complete_authentication finishes it with the URL the
// browser was sent to, when the redirect page did not load. They stand
// for the server's tools while it waits for a sign-in and are MCP tools
// (deferred behind ToolSearch like the others). authenticate needs no
// permission, and its sign-in finishes from the browser; a URL Claude
// submits to complete_authentication is approved by a person each time
// (completeNeedsUser). The texts are Claude Code's.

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
// (Claude Code's B). noPaste is a session where a URL pasted into the
// conversation cannot finish the sign-in (cannotPaste).
func AuthURLText(name, authURL string, reused, remote, noPaste bool) string {
	display := serverDisplayName(name)
	prefix := ""
	if reused {
		prefix = "A sign-in for " + display + " that started earlier is still in progress, so the link below is that sign-in's link, not a new one. If the user says the sign-in page showed an error before they could approve access, ask them to run /mcp and sign in there instead.\n\n"
	}
	complete := MCPName(name, completeToolName)
	var tail string
	if noPaste {
		tail = "\n\n" + pasteRefused + " If the browser shows a connection error on the redirect page, ask the user to run /mcp in this session's terminal, sign in again there, and paste the new redirect URL into the box /mcp shows."
	} else if remote {
		tail = "\n\nThis session is remote, so after authorizing the browser will try to load `" + redirectURI(authURL) + "?code=...` and show a connection error — that's expected. Ask the user to copy the full URL from the browser's address bar and paste it into chat, then call `" + complete + "` with that URL as `callback_url`."
	} else {
		tail = "\n\nIf the browser shows a connection error on the redirect page, ask the user to paste the full URL from the address bar and call `" + complete + "` with it."
	}
	return prefix + "Ask the user to open this URL in their browser to authorize the " + display + " MCP server:\n\n" + authURL +
		"\n\nOnce they complete the flow, the server's tools will become available automatically." + tail
}

// The approval of a pasted redirect URL (Claude Code 2.1.337 to 2.1.354,
// tengu_cobalt_ferrule; live, docs/cc-parity/captures/cc-2.1.354/mcp-signin):
// the URL complete_authentication gets can come from text Claude read,
// and would then connect the server to someone else's account. So a
// person approves it, with No selected, in every permission mode and
// whatever rule allows the tool; a session that cannot ask refuses it.
const (
	// PastedURLReason is what the prompt says besides the tool's
	// description (Claude Code's decision reason, "Claude submitted …").
	PastedURLReason = "sxh submitted this URL. Approve only if you started this sign-in and just copied it from your own browser. A URL from anywhere else can connect this server to someone else's account."
	pasteRefused    = "A URL pasted into this conversation cannot finish this sign-in."
	// PasteRefusedText is complete_authentication's answer in a session
	// that cannot ask.
	PasteRefusedText = pasteRefused + " Ask the user to run /mcp in this session's terminal and sign in again there. If the browser then shows a connection error, they should paste the address from the browser's address bar into the box /mcp shows."
)

// cannotPaste reports whether nobody can approve a pasted redirect URL
// in the session (Claude Code's te): dontAsk mode,
// permissions.denyInsteadOfPrompting, or an unattended session.
func (m *Module) cannotPaste(ctx context.Context, sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if m.app.Unattended(ctx, sessionID) || m.app.DenyInsteadOfPrompting(ctx, sessionID) {
		return true
	}
	if nonInteractive, _, _ := m.headlessOf(ctx, sessionID); nonInteractive {
		return true
	}
	mode, _, err := m.app.PermissionMode(ctx, sessionID)
	return err == nil && mode == permissions.ModeDontAsk
}

// isCompleteTool reports whether a session's tool is the
// complete_authentication of a server waiting for a sign-in (not a
// server's own tool of that name).
func (m *Module) isCompleteTool(snap *snapshot, tool string) bool {
	if !strings.HasSuffix(tool, "__"+completeToolName) {
		return false
	}
	for _, st := range m.pool.States(snap.key) {
		if st.Status == mcp.StatusNeedsAuth && MCPName(st.Name, completeToolName) == tool {
			return true
		}
	}
	return false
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
	t.m.pool.Register(snap.key, e.cfg)
	// The sign-in finishes from the browser: once the redirect arrives
	// the code is exchanged and the server connected, in every permission
	// mode (Claude Code 2.1.354, D354-127). A sign-in in progress that
	// started less than signInReuse ago is handed out again.
	si, reused, err := t.m.startSignIn(ctx, snap.key, name, signInReuse)
	if err != nil {
		return text("error", "Failed to start OAuth flow for "+display+": "+err.Error()+". Ask the user to run /mcp and authenticate manually.")
	}
	res, _ := text("auth_url", AuthURLText(name, si.flow.AuthorizeURL, reused, remoteSession(), t.m.cannotPaste(ctx, sessionID)))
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

// PromptAbout implements tools.Abouter: the approval of a pasted URL.
func (t *mcpCompleteAuthTool) PromptAbout() tools.About {
	return tools.About{Name: t.cfg.Name + " — Complete Authentication",
		Description: "Finishes signing in to " + serverDisplayName(t.cfg.Name) + ".", DefaultNo: true}
}

// pendingFor is the sign-in in progress a call's session shares.
func (t *mcpCompleteAuthTool) pendingFor(ctx context.Context) *signIn {
	ws := t.workspace
	if cc, ok := tools.CallFrom(ctx); ok && cc.SessionID != "" {
		if snap, _, err := t.m.serverOf(ctx, cc.SessionID, t.cfg.Name, false); err == nil {
			ws = snap.key
		}
	}
	t.m.auth.mu.Lock()
	defer t.m.auth.mu.Unlock()
	return t.m.auth.pending[authKey(ws, t.cfg.Name)]
}

// check is the refusal of a call that cannot finish the sign-in, ""
// when it can.
func (t *mcpCompleteAuthTool) check(si *signIn, raw string) string {
	display := serverDisplayName(t.cfg.Name)
	switch {
	case si == nil:
		return "No OAuth flow is in progress for " + display + "; it may have timed out. Call `" + MCPName(t.cfg.Name, authToolName) + "` to start a new one, then, once the user has approved it, ask them for the full URL in their browser's address bar."
	case !hasCodeOrError(raw):
		return "Invalid callback URL: missing authorization code. Ask the user to paste the full redirect URL from their browser's address bar, including the `?code=...&state=...` query string."
	case !si.flow.Matches(raw):
		return "That callback URL belongs to a different sign-in attempt for " + display + " (its state does not match the flow in progress), or carries no authorization code. The current flow is still waiting: ask the user for the URL from the page this sign-in opened, then retry."
	}
	return ""
}

func callbackURL(input json.RawMessage) string {
	var a struct {
		CallbackURL string `json:"callback_url"`
	}
	_ = json.Unmarshal(input, &a)
	return a.CallbackURL
}

// Validate implements tools.Validator (Claude Code's validateInput): a
// call that cannot finish the sign-in is refused before anyone is asked.
func (t *mcpCompleteAuthTool) Validate(ctx context.Context, input json.RawMessage) string {
	if cc, ok := tools.CallFrom(ctx); ok && t.m.cannotPaste(ctx, cc.SessionID) {
		return PasteRefusedText
	}
	return t.check(t.pendingFor(ctx), callbackURL(input))
}

func (t *mcpCompleteAuthTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	name, display := t.cfg.Name, serverDisplayName(t.cfg.Name)
	auth := MCPName(name, authToolName)
	text := func(status, msg string) (tools.Result, error) {
		return tools.Result{Output: msg, Data: map[string]any{"status": status, "server": name}}, nil
	}
	raw, si := callbackURL(input), t.pendingFor(ctx)
	if refusal := t.check(si, raw); refusal != "" {
		return text("error", refusal)
	}
	// Its error is the sign-in's (the server refused), or another
	// redirect came first: either way the sign-in ends, which done tells.
	_ = si.flow.Complete(raw)
	select {
	case <-si.done:
	case <-ctx.Done():
		return tools.Result{}, ctx.Err()
	}
	switch {
	case si.err == nil:
		return text("success", "Authentication complete for "+display+". The server's tools should now be available.")
	case errors.Is(si.err, context.Canceled):
		return text("error", "The OAuth flow for "+display+" was cancelled (a newer attempt may have superseded it). Call `"+auth+"` again to restart.")
	}
	return text("error", "Authentication failed for "+display+": "+si.err.Error())
}
