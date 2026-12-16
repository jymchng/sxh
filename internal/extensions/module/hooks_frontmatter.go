package extmodule

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
)

// frontmatterHooks reads the "hooks" of a skill's or an agent's
// frontmatter as session hooks (Claude Code 2.1.337): scope "session",
// source "skill:<name>" or "agent:<name>"; in an agent, Stop hooks are
// SubagentStop hooks. Entries that do not fit are dropped.
func frontmatterHooks(raw json.RawMessage, kind, name, root string, stopIsSubagent bool) []hooks.Hook {
	if len(raw) == 0 {
		return nil
	}
	lists, _, err := config.ParseHookListsWith(raw, config.HookWordingFrontmatter)
	if err != nil {
		return nil
	}
	var out []hooks.Hook
	for _, ev := range config.HookEvents {
		for i, spec := range lists[ev] {
			event := ev
			if stopIsSubagent && ev == hooks.Stop {
				event = hooks.SubagentStop
			}
			h := hooks.FromSpec(event, spec, "session", kind+":"+name)
			h.ID = fmt.Sprintf("%s:%s:%s:%d", kind, name, ev, i)
			if kind == "skill" {
				h.Skill, h.SkillRoot = name, root
			} else {
				h.Agent = name
				h.Once = false // once is a skill's only
			}
			out = append(out, h)
		}
	}
	return out
}

// onSkillLoaded registers the hooks of an invoked skill for the rest of
// the session.
func (m *Module) onSkillLoaded(ctx context.Context, env events.Envelope) {
	var p struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.Name == "" {
		return
	}
	m.noteSkillUsed(p.Name)
	snap := m.sessionView(ctx, env.SessionID)
	if snap == nil {
		return
	}
	var sk *extensions.Skill
	for i := range snap.skills {
		if snap.skills[i].Name == p.Name {
			sk = &snap.skills[i]
		}
	}
	if sk != nil {
		if plugin := pluginOf(sk.Source); plugin != "" {
			m.notePluginUsed(ctx, env.SessionID, plugin)
		}
	}
	if sk == nil || len(sk.Hooks) == 0 {
		return
	}
	list := frontmatterHooks(sk.Hooks, "skill", sk.Name, sk.Dir, false)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessionHooks == nil {
		m.sessionHooks = map[string][]hooks.Hook{}
	}
	for _, h := range m.sessionHooks[env.SessionID] {
		if h.Skill == sk.Name {
			return // registered already
		}
	}
	m.sessionHooks[env.SessionID] = append(m.sessionHooks[env.SessionID], list...)
	m.promptChanged()
}

// agentHooksKey marks a context resolving a subagent's definition hooks.
type agentHooksKey struct{}

// withSessionHooks adds a session's own hooks to its snapshot: those of
// the skills it invoked (a once hook leaves after its first run) and, in
// a subagent's session, those of its agent's definition.
func (m *Module) withSessionHooks(ctx context.Context, sessionID string, snap *snapshot) *snapshot {
	if snap == nil || snap.off || sessionID == "" {
		return snap
	}
	m.mu.Lock()
	var extra []hooks.Hook
	for _, h := range m.sessionHooks[sessionID] {
		if !m.onceDone[h.ID] {
			extra = append(extra, h)
		}
	}
	m.mu.Unlock()
	// Resolving the definitions views the session's own plugins again
	// (sessionPluginAgents); that inner view skips the agent hooks, or a
	// subagent of a --plugin-dir session would recurse without end.
	if sess, err := m.app.SessionGet(ctx, sessionID); err == nil && sess.Kind == session.KindSubagent && ctx.Value(agentHooksKey{}) == nil {
		if typ := strings.TrimSpace(sess.Metadata["subagent_type"]); typ != "" {
			if set, err := m.app.Agents().DefinitionsFor(context.WithValue(ctx, agentHooksKey{}, true), sessionID); err == nil {
				if def, ok := set.Get(typ); ok {
					extra = append(extra, frontmatterHooks(def.Hooks, "agent", def.Name, "", true)...)
				}
			}
		}
	}
	if len(extra) == 0 {
		return snap
	}
	c := *snap
	c.hooks = append(append([]hooks.Hook(nil), snap.hooks...), extra...)
	return &c
}
