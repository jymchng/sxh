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
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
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
	s.SetHookScriptLister(m.HookScriptPaths)
	s.SetSessionEndRunner(m.clientExit)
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
	s.SetStopHookInput(m.stopHookInput)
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
	if hooks.CarriesEffort(event) && p.Model == "" {
		// Claude Code 2.1.345: "model" (the id) and "context_window"
		// {context_window_size} beside effort.
		if provider, model := m.app.ModelSelection(sess); model != "" {
			p.Model = model
			if w := m.contextWindow(ctx, provider, model); w > 0 {
				p.ContextWindow = &hooks.ContextWindow{ContextWindowSize: w}
			}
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
	dir := m.app.NamedToolResultsDir(context.Background(), sess) // CLAUDE_CODE_PROJECT_DIR_NAME may name the folder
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
	// A server that is still connecting is waited for, within the
	// hook's time (Claude Code 2.1.351, captures/cc-2.1.351/hooks-mcp-
	// tool: a server whose initialize took 4 s under -p, and 20 s in
	// the TUI, was called once it was ready). CallHook joins a connection
	// in progress and starts one that was not started yet. A server that
	// was lost is connected again at once, and a call lost with its
	// session made once more (Pool.CallHook; Claude Code 2.1.354,
	// captures/cc-2.1.354/mcp-hook-reconnect).
	res, err := m.pool.CallHook(ctx, snap.key, h.Server, h.Tool, args)
	if errors.Is(err, mcp.ErrNotConnected) {
		m.app.Logger().Warn("extensions: mcp_tool hook skipped: its server is not connected", "server", h.Server, "tool", h.Tool, "err", err)
		return "", false, fmt.Errorf("MCP server '%s' not connected", h.Server)
	}
	if err != nil {
		if s := mcp.CallErrorText(err); s != "" && ctx.Err() == nil {
			m.app.Logger().Debug("extensions: mcp_tool hook error", "server", h.Server, "tool", h.Tool, "err", err)
			err = errors.New(s)
		}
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
// <task-notification> (rewakeNotice); any other answer (systemMessage,
// additional context) reaches the model at its next turn, as Claude
// Code's async_hook_response.
func (m *Module) asyncHookDone(event string, p hooks.Payload, o hooks.Outcome) {
	name := hooks.HookName(event, hookSubject(event, p))
	m.record(p.SessionID, p.TurnID, p.ToolName, p.ToolUseID, o)
	if o.Hook.AsyncRewake {
		if m.rewakeNotice(event, name, p, o) {
			return
		}
	}
	var texts []string
	if o.SystemMessage != "" {
		// Claude Code 2.1.358 hands the model a background hook's
		// systemMessage under the same words as its additional context
		// (live, parity run oddhooks/pre-async-slow: "PreToolUse:Bash
		// hook additional context: later").
		texts = append(texts, name+" hook additional context: "+o.SystemMessage)
	}
	failed := !o.JSON && (o.Failed || o.TimedOut || o.ExitCode != 0)
	switch {
	case o.AdditionalContext != "" && o.JSON:
		texts = append(texts, name+" hook additional context: "+o.AdditionalContext)
	case failed && o.ExitCode == 2 && asyncReportEvents[event]:
		// Claude Code 2.1.345: the model is told about a background
		// hook that exited with code 2 (it blocked nothing).
		texts = append(texts, name+asyncExit2Text+asyncStderr(o.Stderr))
	}
	if failed && p.SessionID != "" {
		// A background hook that failed is shown to the user (Claude
		// Code 2.1.345: "<name> hook failed", or "<name> hook reported
		// a problem" for exit code 2, then its stderr).
		stderr := strings.TrimSpace(nonEmpty(o.Stderr, o.Message))
		row := map[string]any{
			"hook_name": name, "hook_event": event, "async": true,
			"command": clipText(o.Hook.Label(), maxEventCommand),
			"stdout":  clipText(o.Stdout, 2000), "exit_code": o.ExitCode,
		}
		if o.ExitCode == 2 {
			row["subtype"], row["text"], row["blocking_error"] = RowHookBlockingError, name+" hook reported a problem: "+stderr, stderr
		} else {
			row["subtype"], row["text"], row["stderr"] = RowHookNonBlockingError, name+" hook failed: "+stderr, stderr
		}
		m.hookRow(context.Background(), hookRun{log: p.SessionID, turnID: p.TurnID, callID: p.ToolUseID}, row)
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

// EventHookRewakeHeld (durable): asyncRewake hooks woke the session more
// times in a row than the cap allows; the wake-ups now start no turn and
// their text waits for the next one. Payload: {hook_event, command,
// limit, message}; message is Claude Code's notification text.
const EventHookRewakeHeld = "hook.rewake_held"

// rewakeNotice handles the end of an asyncRewake hook as Claude Code
// 2.1.337 does (f4t; hooks/rewake.go) and reports whether the outcome
// was dealt with. Exit code 2 wakes the model: its text is the hook's
// rewakeMessage (default `Stop hook blocking error from command
// "<name>":`) and the hook's stderr (else stdout); the summary is the
// rewakeSummary an official plugin's hook printed, else the hook's
// rewakeSummary, else "Stop hook feedback". A hook that only failed to
// open its own script is reported once as a broken installation. Past
// the wake limit the notice starts no turn: its text waits for the
// model's next request.
func (m *Module) rewakeNotice(event, name string, p hooks.Payload, o hooks.Outcome) bool {
	ctx := context.Background()
	h := o.Hook
	var script hooks.ScriptPath
	var broken bool
	var brokenOut string
	if o.ExitCode == 2 {
		script, brokenOut, broken = hooks.BrokenScript(o.Stdout, o.Stderr, m.hookScripts(ctx, p, h), func(path string) bool {
			f, err := os.Open(path)
			if err != nil {
				return false
			}
			_ = f.Close()
			return true
		})
	}
	if m.rewakeRepeats.Repeat(name+"\n"+h.Command, brokenOut, broken) {
		m.app.Logger().Warn("extensions: asyncRewake hook exited 2 again because its script cannot be opened; already reported, not waking the model",
			"hook", name, "command", h.Command, "script", script.Path)
		return true
	}
	if o.ExitCode != 2 {
		return false
	}
	prefix, summary := h.RewakeMessage, h.RewakeSummary
	out := o.Stderr
	if strings.TrimSpace(out) == "" {
		out = o.Stdout
	}
	switch {
	case broken:
		prefix, summary = hooks.BrokenScriptTexts(event, name, script)
		out = brokenOut
	default:
		if prefix == "" {
			prefix = hooks.RewakePrefix(name)
		}
		if h.Plugin != "" && hooks.OfficialMarketplace(h.PluginMarketplace) {
			if s := hooks.OutputRewakeSummary(o.Stdout); s != "" {
				summary = s
			}
		}
		if summary == "" {
			summary = hooks.RewakeSummaryDefault
		}
	}
	wake, announce := m.rewakeLimiter(ctx, p.SessionID).Allow(event, h.Command, o.Duration, stopHookCap())
	if !wake {
		summary += hooks.RewakeHeldSuffix
	}
	text := "<task-notification>\n<summary>" + xmlEscape(summary) + "</summary>\n" +
		xmlEscape(prefix+" "+strings.TrimSpace(out)) + "\n</task-notification>"
	if !wake {
		if announce {
			limit := stopHookCap()
			msg := fmt.Sprintf("A background hook woke Claude %d consecutive times\u2014holding its output for the next turn. "+
				"For Stop/SubagentStop hooks, check stop_hook_active in the input and return success while it's true. "+
				"Set CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit.", limit)
			_ = m.app.Events().Durable(ctx, p.SessionID, EventHookRewakeHeld, map[string]any{
				"hook_event": event, "command": h.Command, "limit": limit, "message": msg,
			})
		}
		m.mu.Lock()
		if m.asyncNotes == nil {
			m.asyncNotes = map[string][]string{}
		}
		m.asyncNotes[p.SessionID] = append(m.asyncNotes[p.SessionID], text)
		m.mu.Unlock()
		return true
	}
	if err := m.app.DeliverHookNotice(ctx, p.SessionID, text); err != nil {
		m.app.Logger().Warn("extensions: async hook notice not delivered", "session", p.SessionID, "error", err.Error())
	}
	return true
}

// hookScripts lists the script files the command hook names
// (hooks.ScriptPaths), with the placeholders of its plugin root, the
// project directory and the home directory replaced.
func (m *Module) hookScripts(ctx context.Context, p hooks.Payload, h hooks.Hook) []hooks.ScriptPath {
	command := h.Command
	if h.RawCommand != "" {
		command = h.RawCommand
	}
	claude := strings.NewReplacer("SXH_PLUGIN_ROOT", "CLAUDE_PLUGIN_ROOT", "SXH_PROJECT_DIR", "CLAUDE_PROJECT_DIR")
	command = claude.Replace(command)
	args := h.Args
	for i := range args {
		if i == 0 {
			args = append([]string(nil), args...)
		}
		args[i] = claude.Replace(args[i])
	}
	project := p.Cwd
	if sess, err := m.app.SessionGet(ctx, p.SessionID); err == nil && sess.WorkspacePath != "" {
		project = sess.WorkspacePath
	}
	root := h.PluginRoot
	if root == "" {
		root = h.SkillRoot
	}
	home, _ := os.UserHomeDir()
	return hooks.ScriptPaths(command, args, root, project, home)
}

// HookScriptPaths lists the script files (absolute, cleaned, sorted)
// that the session's PreToolUse and PermissionRequest command hooks
// run: what Claude Code 2.1.346's auto mode guards against the model's
// own edits (D346-34; application.Services.HookScriptPaths).
func (m *Module) HookScriptPaths(ctx context.Context, sessionID string) []string {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, h := range snap.hooks {
		if (h.Event != hooks.PreToolUse && h.Event != hooks.PermissionRequest) || h.TypeOf() != config.HookCommand {
			continue
		}
		for _, sp := range m.hookScripts(ctx, hooks.Payload{SessionID: sessionID, Cwd: snap.workspace}, h) {
			p := filepath.Clean(sp.Path)
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// rewakeLimiter is the wake limit of the session's main session (a
// subagent's hooks count with its main session's, as in Claude Code).
func (m *Module) rewakeLimiter(ctx context.Context, sessionID string) *hooks.WakeLimiter {
	if root := m.app.SessionRoot(ctx, sessionID); root != "" {
		sessionID = root
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rewakeLimits == nil {
		m.rewakeLimits = map[string]*hooks.WakeLimiter{}
	}
	w := m.rewakeLimits[sessionID]
	if w == nil {
		w = &hooks.WakeLimiter{}
		m.rewakeLimits[sessionID] = w
	}
	return w
}

// rewakeTurnStart forgets the session's wakes when a turn starts that
// no hook started (Claude Code's m6r: a main-thread query that is not
// stop_hook_active).
func (m *Module) rewakeTurnStart(ctx context.Context, t application.TurnStart) {
	if t.Meta["trigger"] == application.TriggerAsyncHookRewake || t.Meta[MetaStopHook] != "" {
		return
	}
	if root := m.app.SessionRoot(ctx, t.SessionID); root != "" && root != t.SessionID {
		return // a subagent's turn
	}
	m.mu.Lock()
	w := m.rewakeLimits[t.SessionID]
	m.mu.Unlock()
	if w != nil {
		w.Reset()
	}
}

// asyncNotice hands the model the answers of background hooks that
// finished since its last request.
func (m *Module) asyncNotice(_ context.Context, sessionID string) string {
	m.mu.Lock()
	texts := m.asyncNotes[sessionID]
	delete(m.asyncNotes, sessionID)
	m.mu.Unlock()
	return joinAsyncReports(texts)
}

// Background hook reports (Claude Code 2.1.346, probed).
const (
	// asyncExit2Text follows the hook's name in what the model is told
	// about a background hook that exited with code 2.
	asyncExit2Text = " hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: "
	// asyncReportBudget bounds the characters of the reports sent with
	// one request (measured between 29,094 and 30,213); the rest are
	// left out and counted.
	asyncReportBudget = 30000
	// asyncStderrMax is the longest stderr given whole; a longer one
	// keeps asyncStderrKeep characters at each end.
	asyncStderrMax  = 10000
	asyncStderrKeep = 5000
)

// asyncReportEvents are the events whose background hooks report an
// exit code 2 to the model.
var asyncReportEvents = map[string]bool{hooks.PreToolUse: true, hooks.PostToolUse: true, hooks.PostToolUseFailure: true}

// asyncStderr is a background hook's stderr as the model reads it.
func asyncStderr(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= asyncStderrMax {
		return string(r)
	}
	return string(r[:asyncStderrKeep]) + fmt.Sprintf("\n\n... [%d characters truncated] ...\n\n", len(r)-2*asyncStderrKeep) + string(r[len(r)-asyncStderrKeep:])
}

// joinAsyncReports joins the reports of one request: whole while they
// fit asyncReportBudget, then "N more background hook reports were left
// out." under the last one given.
func joinAsyncReports(texts []string) string {
	total, n := 0, 0
	for _, t := range texts {
		if n > 0 && total+len([]rune(t)) > asyncReportBudget {
			break
		}
		total += len([]rune(t))
		n++
	}
	out := strings.Join(texts[:n], "\n\n")
	if left := len(texts) - n; left > 0 {
		out += fmt.Sprintf("\n%d more background hook reports were left out.", left)
	}
	return out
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
	m.promptChanged()
}
