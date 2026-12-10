package extmodule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/settings"
)

// Settings keys of http hooks (Claude Code 2.1.337).
const (
	keyAllowedHTTPHookURLs    = "allowedHttpHookUrls"
	keyHTTPHookAllowedEnvVars = "httpHookAllowedEnvVars"
)

// wireRunner connects the hook runner to the daemon: the common input
// fields, the "if" rules, the overflow files, the handlers of the prompt,
// agent, mcp_tool and http types, background hooks and once hooks.
func (m *Module) wireRunner(s *application.Services) {
	r := m.runner
	r.Enrich = m.enrichPayload
	r.If = func(rule string, p hooks.Payload) bool {
		def, _ := s.ToolDefinition(p.ToolName)
		return permissions.HookIfMatches(rule, def, p.ToolName, p.ToolInput, p.Cwd)
	}
	r.Overflow = m.hookOverflow
	r.Prompt = func(ctx context.Context, h hooks.Hook, p hooks.Payload, prompt string) (hooks.Verdict, error) {
		v, err := s.HookPrompt(ctx, p.SessionID, h.Event, h.Model, prompt)
		return hooks.Verdict(v), err
	}
	r.Agent = func(ctx context.Context, h hooks.Hook, p hooks.Payload, prompt, _ string) (hooks.Verdict, error) {
		v, err := s.HookAgent(ctx, p.SessionID, h.Event, h.Model, prompt, p.TranscriptPath)
		return hooks.Verdict(v), err
	}
	r.MCPTool = m.hookMCPTool
	r.HTTPAllowed = m.httpAllowed
	r.AsyncDone = m.asyncHookDone
	r.Once = m.onceRan
	r.Attended = func(sessionID string) bool {
		headless, _, _ := m.headlessOf(context.Background(), sessionID)
		return !headless && !s.Unattended(context.Background(), sessionID)
	}
	r.Entrypoint = func(sessionID string) string {
		return s.SessionEntrypoint(context.Background(), sessionID)
	}
	r.MainSession = func(sessionID string) string {
		return s.SessionRoot(context.Background(), sessionID)
	}
}

// enrichPayload fills the common input fields Claude Code 2.1.337 sends:
// prompt_id (the turn of the user's prompt), permission_mode ("default"
// for manual), effort when the model takes one, agent_id and agent_type
// within a subagent.
func (m *Module) enrichPayload(ctx context.Context, event string, p *hooks.Payload) {
	if p.SessionID == "" {
		return
	}
	sess, err := m.app.SessionGet(ctx, p.SessionID)
	if err != nil {
		return
	}
	if p.Cwd == "" {
		p.Cwd = application.SessionCwd(sess)
	}
	if p.PromptID == "" {
		p.PromptID = nonEmptyStr(p.TurnID, sess.CurrentTurnID)
	}
	if hooks.CarriesMode(event) && p.PermissionMode == "" {
		if mode, _, err := m.app.PermissionMode(ctx, p.SessionID); err == nil {
			p.PermissionMode = string(mode)
		}
	}
	if hooks.CarriesEffort(event) && p.Effort == nil {
		if e := m.app.HookEffort(ctx, p.SessionID); e != "" {
			p.Effort = &hooks.Effort{Level: e}
		}
	}
	if sess.Kind == session.KindSubagent && p.AgentID == "" {
		p.AgentID, p.AgentType = sess.ID, sess.Metadata["subagent_type"]
	}
	if p.ScratchpadDir == "" {
		p.ScratchpadDir = m.app.ScratchpadDir(ctx, p.SessionID)
	}
}

func nonEmptyStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// hookOverflow saves a hook text over the 10,000-character cap where
// Claude Code does: <session>/tool-results/hook-<id>-<sha256>-<field>.txt.
func (m *Module) hookOverflow(sessionID, hookID, field, text string) (string, error) {
	if !m.Home.Valid() || sessionID == "" {
		return "", errors.New("no session directory")
	}
	sess, err := m.app.SessionGet(context.Background(), sessionID)
	if err != nil {
		return "", err
	}
	dir := m.Home.ToolResults(sess.WorkspacePath, sessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(text))
	path := filepath.Join(dir, "hook-"+sanitizeID(hookID)+"-"+hex.EncodeToString(sum[:])[:32]+"-"+field+".txt")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func sanitizeID(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 {
			return '_'
		}
		return r
	}, s)
}

// hookMCPTool calls the tool of an mcp_tool hook on a connected server
// of the session's workspace.
func (m *Module) hookMCPTool(ctx context.Context, h hooks.Hook, p hooks.Payload, args json.RawMessage) (string, bool, error) {
	snap := m.sessionView(ctx, p.SessionID)
	if snap == nil || m.pool == nil {
		return "", false, fmt.Errorf("MCP server '%s' not connected", h.Server)
	}
	connected := false
	for _, st := range m.pool.States(snap.key) {
		if st.Name == h.Server && st.Status == mcp.StatusConnected {
			connected = true
		}
	}
	if !connected {
		return "", false, fmt.Errorf("MCP server '%s' not connected", h.Server)
	}
	res, err := m.pool.CallTool(ctx, snap.key, h.Server, h.Tool, args)
	if err != nil {
		return "", false, err
	}
	var text []string
	for _, c := range res.Content {
		if c.Type == "text" {
			text = append(text, c.Text)
		}
	}
	if res.IsError {
		msg := strings.Join(text, "\n")
		if msg == "" {
			msg = "MCP tool returned an error"
		}
		return msg, true, nil
	}
	return strings.Join(text, "\n"), false, nil
}

// httpAllowed applies allowedHttpHookUrls and httpHookAllowedEnvVars:
// the lists of every settings file merge, except that when the managed
// settings do not set a list, the others do not apply to managed hooks.
func (m *Module) httpAllowed(sessionID string, h hooks.Hook) (string, []string) {
	snap := m.sessionSettings(context.Background(), sessionID)
	if snap == nil {
		return "", nil
	}
	keep := func(sc settings.Scope) bool { return true }
	if h.Scope == string(settings.ScopeManaged) {
		if e := snap.Entry(keyAllowedHTTPHookURLs); e != nil {
			if _, ok := e.ByScope[settings.ScopeManaged]; !ok {
				keep = func(settings.Scope) bool { return false }
			}
		}
	}
	if urls, set := snap.StringsFrom(keyAllowedHTTPHookURLs, keep); set {
		ok := false
		for _, pat := range urls {
			ok = ok || hooks.MatchHookURL(pat, h.URL)
		}
		if !ok {
			return "HTTP hook blocked: " + h.URL + " does not match any pattern in allowedHttpHookUrls", nil
		}
	}
	keepEnv := func(sc settings.Scope) bool { return true }
	if h.Scope == string(settings.ScopeManaged) {
		if e := snap.Entry(keyHTTPHookAllowedEnvVars); e != nil {
			if _, ok := e.ByScope[settings.ScopeManaged]; !ok {
				keepEnv = func(settings.Scope) bool { return false }
			}
		}
	}
	allowed, set := snap.StringsFrom(keyHTTPHookAllowedEnvVars, keepEnv)
	if !set {
		return "", nil
	}
	in := map[string]bool{}
	for _, v := range allowed {
		in[v] = true
	}
	vars := []string{}
	for _, v := range h.AllowedEnvVars {
		if in[v] {
			vars = append(vars, v)
		}
	}
	return "", vars
}

// asyncHookDone delivers what a background hook said. An asyncRewake
// hook that exited with code 2 wakes the model with a
// <task-notification>; any other answer (systemMessage, additional
// context) reaches the model at its next turn, as Claude Code's
// async_hook_response.
func (m *Module) asyncHookDone(event string, p hooks.Payload, o hooks.Outcome) {
	name := hooks.HookName(event, hookSubject(event, p))
	m.record(p.SessionID, p.TurnID, p.ToolName, p.ToolUseID, o)
	if o.Hook.AsyncRewake && o.ExitCode == 2 {
		summary := "Stop hook feedback"
		out := strings.TrimSpace(o.Stderr)
		if out == "" {
			out = strings.TrimSpace(o.Stdout)
		}
		text := "<task-notification>\n<summary>" + xmlEscape(summary) + "</summary>\n" +
			xmlEscape("Stop hook blocking error from command \""+name+"\": "+out) + "\n</task-notification>"
		if err := m.app.DeliverHookNotice(context.Background(), p.SessionID, text); err != nil {
			m.app.Logger().Warn("extensions: async hook notice not delivered", "session", p.SessionID, "error", err.Error())
		}
		return
	}
	var texts []string
	if o.SystemMessage != "" {
		texts = append(texts, o.SystemMessage)
	}
	switch {
	case o.AdditionalContext != "" && o.JSON:
		texts = append(texts, name+" hook additional context: "+o.AdditionalContext)
	case !o.JSON && strings.TrimSpace(o.Stdout) != "" && o.ExitCode == 0:
		texts = append(texts, name+" hook success: "+strings.TrimSpace(o.Stdout))
	}
	if len(texts) == 0 {
		return
	}
	// Claude Code's async_hook_response row ("Async hook <Event>
	// completed", shown in the detailed transcript only).
	m.hookRow(context.Background(), hookRun{log: p.SessionID, turnID: p.TurnID, callID: p.ToolUseID}, map[string]any{
		"subtype": RowAsyncHookResponse, "text": "", "hook_name": name, "hook_event": event,
	})
	m.mu.Lock()
	if m.asyncNotes == nil {
		m.asyncNotes = map[string][]string{}
	}
	m.asyncNotes[p.SessionID] = append(m.asyncNotes[p.SessionID], texts...)
	m.mu.Unlock()
}

// asyncNotice hands the model the answers of background hooks that
// finished since its last request.
func (m *Module) asyncNotice(_ context.Context, sessionID string) string {
	m.mu.Lock()
	texts := m.asyncNotes[sessionID]
	delete(m.asyncNotes, sessionID)
	m.mu.Unlock()
	return strings.Join(texts, "\n\n")
}

// hookSubject is the subject of an event's hook name: the tool of the
// tool events.
func hookSubject(event string, p hooks.Payload) string {
	switch event {
	case hooks.PreToolUse, hooks.PostToolUse, hooks.PostToolUseFailure, hooks.PermissionRequest, hooks.PermissionDenied:
		return p.ToolName
	}
	return ""
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// onceRan removes a once hook (a skill's) after its first run.
func (m *Module) onceRan(h hooks.Hook) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.onceDone == nil {
		m.onceDone = map[string]bool{}
	}
	m.onceDone[h.ID] = true
}
