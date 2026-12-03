package extmodule

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/extensions"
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
func (m *Module) syncPool(ws string, snap *snapshot) {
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
	for _, sid := range m.sessionsOf(st.Workspace) {
		m.app.Events().Ephemeral(context.Background(), sid, EventMCPStatusChanged, payload)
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

// connectAll starts every runnable server of a snapshot that is not
// connected yet and waits for them (each bounded by the pool's startup
// timeout). Failures are reflected in the pool state, not returned.
func (m *Module) connectAll(ctx context.Context, snap *snapshot) {
	var wg sync.WaitGroup
	for _, e := range snap.servers {
		if e.gate != "" {
			continue
		}
		if st, ok := m.pool.State(snap.workspace, e.cfg.Name); ok && st.Status == mcp.StatusConnected {
			continue
		}
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			_, _ = m.pool.Ensure(ctx, snap.workspace, name)
		}(e.cfg.Name)
	}
	wg.Wait()
}

// kick starts idle servers in the background (used by list methods
// called by a client that may drive the session, so the slash menu
// fills in without waiting).
func (m *Module) kick(snap *snapshot) {
	for _, e := range snap.servers {
		if e.gate != "" {
			continue
		}
		if st, ok := m.pool.State(snap.workspace, e.cfg.Name); ok && st.Status == mcp.StatusIdle {
			go func(name string) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				_, _ = m.pool.Ensure(ctx, snap.workspace, name)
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
	if len(snap.skills) > 0 {
		out = append(out, builtin.NewSkillTool(&skillLoader{m: m, sessionID: info.SessionID, snap: snap}))
	}
	m.connectAll(ctx, snap)
	seen := map[string]bool{}
	for _, st := range m.pool.States(snap.workspace) {
		if st.Status != mcp.StatusConnected {
			continue
		}
		for _, t := range st.Tools {
			name := MCPName(st.Name, t.Name)
			if len(name) > maxToolName || seen[name] {
				m.app.Logger().Warn("extensions: MCP tool skipped (name too long or duplicate)", "server", st.Name, "tool", t.Name)
				continue
			}
			seen[name] = true
			out = append(out, &mcpTool{m: m, workspace: snap.workspace, server: st.Name, tool: t, name: name})
		}
	}
	return out, nil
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
		Name:        t.name,
		Description: clipText(fmt.Sprintf("[MCP server %s] %s", t.server, desc), 4096),
		InputSchema: schema,
		// Server-provided hints (readOnlyHint, ...) are untrusted, so
		// every MCP tool is a network tool: never auto-approved.
		Effects: []tools.Effect{tools.EffectNetwork},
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

func (t *mcpTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	data := map[string]any{"server": t.server, "tool": t.tool.Name}
	res, err := t.m.pool.CallTool(ctx, t.workspace, t.server, t.tool.Name, input)
	if err != nil {
		if ctx.Err() != nil {
			return tools.Result{}, ctx.Err()
		}
		return tools.Result{Output: fmt.Sprintf("MCP server %s: %v", t.server, err), IsError: true, Data: data}, nil
	}
	out := mcp.ContentText(res.Content)
	if out == "" && len(res.StructuredContent) > 0 {
		out = string(res.StructuredContent)
	}
	return tools.Result{Output: out, IsError: res.IsError, Data: data}, nil
}

// skillLoader implements builtin.SkillLoader over a snapshot.
type skillLoader struct {
	m         *Module
	sessionID string
	snap      *snapshot
}

func (l *skillLoader) Load(ctx context.Context, name, arguments string) (builtin.LoadedSkill, bool) {
	if l.snap == nil {
		return builtin.LoadedSkill{}, false
	}
	sk, ok := l.snap.skill(name)
	if !ok || sk.DisableModelInvocation {
		return builtin.LoadedSkill{}, false
	}
	if l.sessionID != "" {
		l.m.armPluginMonitors(ctx, l.sessionID, l.snap, sk.Name) // BG-20: on-skill-invoke
	}
	return builtin.LoadedSkill{Name: sk.Name, Prompt: extensions.SkillPrompt(sk, arguments), Dir: sk.Dir, Path: sk.Path}, true
}

func (l *skillLoader) Names() []string {
	if l.snap == nil {
		return nil
	}
	var out []string
	for _, s := range l.snap.skills {
		if !s.DisableModelInvocation {
			out = append(out, s.Name)
		}
	}
	return out
}

func (l *skillLoader) Loaded(ctx context.Context, sk builtin.LoadedSkill) {
	if l.sessionID == "" {
		return
	}
	payload := map[string]any{"name": sk.Name, "path": sk.Path}
	if cc, ok := tools.CallFrom(ctx); ok {
		payload["turn_id"], payload["call_id"] = cc.TurnID, cc.CallID
	}
	if err := l.m.app.Events().Durable(context.Background(), l.sessionID, EventSkillLoaded, payload); err != nil {
		l.m.app.Logger().Warn("extensions: skill.loaded not recorded", "err", err)
	}
}
