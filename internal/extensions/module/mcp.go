package extmodule

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/envx"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// MCP event type names.
const (
	// EventMCPApprovalRequired (durable): a project MCP server waits for
	// a decision. Payload: {server, workspace, transport, summary,
	// source, fingerprint}.
	EventMCPApprovalRequired = "mcp.server_approval_required"
	// EventMCPApprovalDecided (durable): mcp.approve was called.
	// Payload: {server, approved, all, by}.
	EventMCPApprovalDecided = "mcp.server_approval_decided"
	// EventMCPServerStateChanged (durable): a server was switched on or
	// off for the workspace. Payload: {server, enabled, by}.
	EventMCPServerStateChanged = "mcp.server_state_changed"
	// EventMCPStatusChanged (ephemeral): a server's connection status or
	// lists changed. Payload: {server, status, error?, tools, prompts,
	// resources} (counts). Read mcp.list for the state of record.
	EventMCPStatusChanged = "mcp.status_changed"
	// EventExtensionsReloaded (ephemeral): extensions.reload ran, or a
	// plugin or server decision changed what the workspace loads.
	// Payload: {reason, counts}.
	EventExtensionsReloaded = "extensions.reloaded"
	// EventPluginStateChanged (durable, when a session was named):
	// Payload: {plugin, scope, enabled, digest, by}.
	EventPluginStateChanged = "plugin.state_changed"
)

func init() {
	event.RegisterEphemeral(EventMCPStatusChanged, EventExtensionsReloaded)
}

// MCPToolPrefix starts every MCP tool and prompt name.
const MCPToolPrefix = "mcp__"

var toolNameRE = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// MCPName builds "mcp__<server>__<item>" with characters outside
// [A-Za-z0-9_-] replaced by "_" (provider tool-name rules).
func MCPName(server, item string) string {
	return MCPToolPrefix + server + "__" + toolNameRE.ReplaceAllString(item, "_")
}

// maxToolName is the longest tool name providers accept.
const maxToolName = 64

// syncPool makes the pool match a fresh snapshot: runnable servers are
// registered (not started), everything else is removed.
func (m *Module) syncPool(_ string, snap *snapshot) {
	ws := snap.key
	want := map[string]bool{}
	for _, e := range snap.servers {
		if e.gate == "" {
			want[e.cfg.Name] = true
			m.pool.Register(ws, e.cfg)
		}
	}
	for _, st := range m.pool.States(ws) {
		if !want[st.Name] {
			m.pool.Remove(ws, st.Name)
		}
	}
}

// MCPAuthStates names the MCP servers of a workspace that wait for a
// sign-in (they answered 401) and the other servers known there. The
// home store keeps Claude Code's mcp-needs-auth-cache.json from it.
func (m *Module) MCPAuthStates(workspace string) (needsAuth, others []string) {
	if m.pool == nil {
		return nil, nil
	}
	for _, st := range m.pool.States(workspace) {
		if st.Status == mcp.StatusNeedsAuth {
			needsAuth = append(needsAuth, st.Name)
		} else {
			others = append(others, st.Name)
		}
	}
	return needsAuth, others
}

// onMCPChange forwards pool state changes to the sessions of the
// workspace.
func (m *Module) onMCPChange(st mcp.State) {
	payload := map[string]any{
		"server": st.Name, "status": string(st.Status),
		"tools": len(st.Tools), "prompts": len(st.Prompts), "resources": len(st.Resources),
	}
	if st.Error != "" {
		payload["error"] = st.Error
	}
	key := st.Workspace + "\x00" + st.Name
	m.mu.Lock()
	was := m.mcpWasConnected[key]
	if m.mcpWasConnected == nil {
		m.mcpWasConnected = map[string]bool{}
	}
	m.mcpWasConnected[key] = st.Status == mcp.StatusConnected
	m.mu.Unlock()
	if was && st.Status == mcp.StatusFailed && !st.NextRetry.IsZero() && st.Transport != "stdio" {
		// A remote server dropped and the pool is reconnecting: Claude
		// Code's notice.
		payload["notice"] = DisconnectedNotice(st.Name)
	}
	for _, sid := range m.sessionsOfKey(st.Workspace) {
		m.app.Events().Ephemeral(context.Background(), sid, EventMCPStatusChanged, payload)
	}
	if !was {
		m.ideConnected(st) // ide_editor.go
	}
}

// announceApprovals emits mcp.server_approval_required once per
// session, server and definition while the server is undecided.
func (m *Module) announceApprovals(ctx context.Context, sessionID string, snap *snapshot) {
	for _, e := range snap.servers {
		if e.gate != "pending_approval" {
			continue
		}
		fp := e.cfg.Fingerprint()
		key := sessionID + "\x00" + e.cfg.Name + "\x00" + fp
		m.mu.Lock()
		done := m.announced[key]
		m.announced[key] = true
		m.mu.Unlock()
		if done {
			continue
		}
		err := m.app.Events().Durable(ctx, sessionID, EventMCPApprovalRequired, map[string]any{
			"server": e.cfg.Name, "workspace": snap.workspace, "transport": e.cfg.Transport(),
			"summary": e.cfg.Summary(), "source": e.cfg.Source, "fingerprint": fp,
		})
		if err != nil {
			m.mu.Lock()
			delete(m.announced, key)
			m.mu.Unlock()
		}
	}
}

// kick starts idle servers in the background (used by list methods
// called by a client that may drive the session, so the slash menu
// fills in without waiting).
func (m *Module) kick(snap *snapshot) {
	for _, e := range snap.servers {
		if e.gate != "" {
			continue
		}
		if st, ok := m.pool.State(snap.key, e.cfg.Name); ok && st.Status == mcp.StatusIdle {
			go func(name string) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				_, _ = m.pool.Ensure(ctx, snap.key, name)
			}(e.cfg.Name)
		}
	}
}

// toolProvider contributes the skill tool and the MCP tools of the
// session's workspace. Servers are started here (lazily, on the first
// turn that needs them); a server that fails to start contributes no
// tools and does not fail the turn.
func (m *Module) toolProvider(ws *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	if info.SessionID == "" {
		// tools.list without a session: only the static tool.
		return []tools.Tool{builtin.NewSkillTool(&skillLoader{m: m})}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.pool.StartupTimeout()+5*time.Second)
	defer cancel()
	snap := m.viewFor(ctx, info.SessionID, info.WorkspacePath, info.Config, false)
	if snap.off {
		return nil, nil
	}
	var out []tools.Tool
	// The session's own config says whether it is a print-mode one: the
	// provider runs while the turn is being set up, and must not ask
	// the application for the session.
	m.connectForTurn(ctx, snap, info.Config[ConfigMCPNonInteractive] == "true")
	// The skills of the servers that just connected join the view.
	snap = m.withMCPSkills(snap)
	// The bundled skills make the tool always present, as in Claude
	// Code, unless something shadows every one of them.
	if len(snap.skills) > 0 || len(commandSkills(snap)) > 0 {
		out = append(out, builtin.NewSkillTool(&skillLoader{m: m, sessionID: info.SessionID, snap: snap}))
	}
	// Servers still connecting: the model may wait for them.
	if len(m.pendingServers(snap)) > 0 {
		out = append(out, &waitMCPTool{m: m, snap: snap})
	}
	seen := map[string]bool{}
	nonInteractive := info.Config[ConfigMCPNonInteractive] == "true"
	mcpTools, auth := m.mcpToolsOf(snap, seen, nonInteractive, true)
	out = append(out, auth...)
	for _, mt := range mcpTools {
		out = append(out, mt)
	}
	// Claude Code's resource tools, while a connected server declares
	// resources.
	for _, st := range m.pool.States(snap.key) {
		if st.Status == mcp.StatusConnected && st.Server.HasResources {
			out = append(out, m.resourceTools(snap.key)...)
			break
		}
	}
	// McpEvents and ReadNotifications (Claude Code 2.1.346), while a
	// connected server offers events (feature mcp_events).
	if len(m.eventServers(snap.key)) > 0 {
		out = append(out, m.eventTools(snap.key)...)
	}
	// ToolSearch is offered per model call by filterDeferred (while a
	// built-in or MCP tool is deferred); TaskStop stops MCP tasks
	// (stopTask).
	out = append(out, &toolSearchTool{m: m, tools: mcpTools, snap: snap, seen: seen, nonInteractive: nonInteractive})
	// McpTaskCheck (Claude Code 2.1.347, deferred; left out of -p by
	// the session's tool filter, application.toolMcpTaskCheck).
	out = append(out, &mcpTaskCheckTool{m: m})
	return out, nil
}

// mcpToolsOf lists the model's tools of the connected servers of a view
// that seen does not hold yet (it gains their names), and, withAuth, the
// sign-in tools of the servers waiting for one.
func (m *Module) mcpToolsOf(snap *snapshot, seen map[string]bool, nonInteractive, withAuth bool) (mcpTools []*mcpTool, auth []tools.Tool) {
	for _, st := range m.pool.States(snap.key) {
		if st.Status == mcp.StatusNeedsAuth {
			// A server waiting for a sign-in offers its sign-in tools
			// (Claude Code's auth stubs), except in print mode, where
			// Claude Code does not offer them (2.1.352 to 2.1.354, live:
			// captures cc-2.1.354/mcp-signin).
			if e, ok := snap.server(st.Name); ok && e.gate == "" && !nonInteractive && withAuth {
				auth = append(auth, m.authTools(snap.key, e.cfg)...)
			}
			continue
		}
		if st.Status != mcp.StatusConnected {
			continue
		}
		for _, t := range st.Tools {
			if mcpAppOnly(t) {
				// A tool its server keeps for an app
				// (_meta.ui.visibility: ["app"]) is not the model's: a
				// mod reaches it with $.mcp.call's asApp (mcp_modcall.go).
				continue
			}
			if st.Name == ide.ServerName && !ide.ModelTool(t.Name) {
				// The editor's other tools (openDiff, close_tab, …) are
				// the daemon's own: Claude Code offers the model only
				// mcp__ide__executeCode and mcp__ide__getDiagnostics.
				continue
			}
			name := MCPName(st.Name, t.Name)
			if len(name) > maxToolName || seen[name] {
				m.app.Logger().Warn("extensions: MCP tool skipped (name too long or duplicate)", "server", st.Name, "tool", t.Name)
				continue
			}
			seen[name] = true
			mt := &mcpTool{m: m, workspace: snap.key, server: st.Name, tool: t, name: name}
			mcpTools = append(mcpTools, mt)
		}
	}
	return mcpTools, auth
}

// LateTools implements tools.Source: the tools a server of the turn's
// view added after the turn's tools were listed
// (notifications/tools/list_changed under a call). Claude Code 2.1.358
// runs a call of such a tool in the same turn (live, capture
// cc-2.1.358/extensions-runtime, cases mc1 T_GROW and mc3 T_LATE).
func (t *toolSearchTool) LateTools() []tools.Tool {
	if t.snap == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// The turn's own tools stay as they were listed: seen holds them.
	more, _ := t.m.mcpToolsOf(t.snap, t.seen, t.nonInteractive, false)
	for _, mt := range more {
		t.late = append(t.late, mt)
	}
	return t.late
}

// mcpTool exposes one MCP server tool as an sxh tool.
type mcpTool struct {
	m         *Module
	workspace string
	server    string
	tool      mcp.Tool
	name      string
}

func (t *mcpTool) Definition() tools.Definition {
	schema := t.tool.InputSchema
	if len(schema) == 0 || string(schema) == "null" {
		schema = json.RawMessage(`{"type":"object","properties":{}}`)
	}
	desc := t.tool.Description
	if desc == "" {
		desc = t.tool.Title
	}
	return tools.Definition{
		Name: t.name,
		// The long form: what tool search returns. A definition sent
		// upfront is cut shorter (filterDeferred).
		Description: clipText(fmt.Sprintf("[MCP server %s] %s", t.server, desc), mcpDescriptionLimit(true)),
		InputSchema: schema,
		// Server-provided hints (readOnlyHint, ...) are untrusted, so
		// every MCP tool is a network tool: never auto-approved.
		Effects: []tools.Effect{tools.EffectNetwork},
		// Claude Code runs the calls of a readOnlyHint tool in parallel
		// (the hint changes nothing else: the tool still asks).
		ConcurrencySafe: t.tool.Annotations != nil && t.tool.Annotations.ReadOnlyHint,
	}
}

// Summary implements tools.Summarizer.
func (t *mcpTool) Summary(input json.RawMessage) string {
	title := t.tool.Title
	if title == "" && t.tool.Annotations != nil {
		title = t.tool.Annotations.Title
	}
	if title == "" {
		title = t.tool.Name
	}
	args := strings.TrimSpace(string(input))
	if args == "" || args == "{}" || args == "null" {
		return fmt.Sprintf("%s — %s (MCP)", t.server, title)
	}
	return fmt.Sprintf("%s — %s (MCP) %s", t.server, title, args)
}

// Execute runs the call (mcp_calls.go: elicitation routing and
// auto-backgrounding).
func (t *mcpTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	return t.execute(ctx, input)
}

// skillLoader implements builtin.SkillLoader over a snapshot.
type skillLoader struct {
	m         *Module
	sessionID string
	snap      *snapshot
}

func (l *skillLoader) Loaded(ctx context.Context, sk builtin.LoadedSkill) {
	if l.sessionID == "" {
		return
	}
	payload := map[string]any{"name": sk.Name, "path": sk.Path}
	if sk.Followup != "" && sk.Result == nil {
		// What the model read, for the skills reminder after a
		// compaction.
		content := sk.Prompt
		payload["content"], payload["source"] = content, sk.Source
	}
	if sk.Result != nil {
		payload["context"] = "fork"
		if id, _ := sk.Result.Data["child_session_id"].(string); id != "" {
			payload["child_session_id"] = id
		}
	}
	if cc, ok := tools.CallFrom(ctx); ok {
		payload["turn_id"], payload["call_id"] = cc.TurnID, cc.CallID
	}
	if err := l.m.app.Events().Durable(context.Background(), l.sessionID, EventSkillLoaded, payload); err != nil {
		l.m.app.Logger().Warn("extensions: skill.loaded not recorded", "err", err)
	}
}

// MCP tool descriptions are cut at 4,096 characters when the definition
// is sent upfront and at 16,384 when tool search loads it;
// CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH sets both (Claude Code).
const (
	mcpDescriptionUpfront = 4096
	mcpDescriptionSearch  = 16384
)

func mcpDescriptionLimit(search bool) int {
	if n, err := strconv.Atoi(strings.TrimSpace(envx.Get("CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH"))); err == nil && n > 0 {
		return n
	}
	if search {
		return mcpDescriptionSearch
	}
	return mcpDescriptionUpfront
}

// upfrontDescriptions cuts the MCP definitions of a request that are
// not deferred to the upfront length.
func upfrontDescriptions(defs []tools.Definition) []tools.Definition {
	limit := mcpDescriptionLimit(false)
	for i, d := range defs {
		if isMCPDef(d) && !d.Deferred && len(d.Description) > limit {
			defs[i].Description = clipText(d.Description, limit)
		}
	}
	return defs
}

// DisconnectedNotice is Claude Code's notice for a remote MCP server
// that dropped while the client reconnects.
func DisconnectedNotice(server string) string {
	return `MCP server "` + server + `" disconnected · still retrying · open /mcp to reconnect now`
}
