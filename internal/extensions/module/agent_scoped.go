package extmodule

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// A subagent's own extensions, from its agent definition (Claude Code's
// agent frontmatter keys hooks, mcpServers and skills; the agents module
// writes them into the subagent session's config at spawn).

// withAgentHooks adds a subagent's frontmatter hooks to its view; its
// Stop hooks run as SubagentStop, as in Claude Code.
func withAgentHooks(cfg map[string]string, snap *snapshot) *snapshot {
	raw := cfg[application.ConfigAgentHooks]
	if raw == "" || snap == nil || snap.off {
		return snap
	}
	byEvent, err := hooks.ParseHooksJSON([]byte(raw), "")
	if err != nil || len(byEvent) == 0 {
		return snap
	}
	if stop, ok := byEvent[hooks.Stop]; ok {
		byEvent[hooks.SubagentStop] = append(byEvent[hooks.SubagentStop], stop...)
		delete(byEvent, hooks.Stop)
	}
	cp := *snap
	cp.hooks = append(append([]hooks.Hook(nil), snap.hooks...), hooks.FromConfig(byEvent, "agent", "agent frontmatter")...)
	return &cp
}

// withAgentServers adds a subagent's inline MCP servers (the
// {name: config} items of its mcpServers) to its dynamic scope; a name
// refers to a server of the set it already has.
func withAgentServers(dynamic, raw string) string {
	if raw == "" {
		return dynamic
	}
	var items []json.RawMessage
	if json.Unmarshal([]byte(raw), &items) != nil {
		return dynamic
	}
	doc := map[string]any{}
	if dynamic != "" && json.Unmarshal([]byte(dynamic), &doc) != nil {
		return dynamic
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	added := false
	for _, it := range items {
		var m map[string]any
		if json.Unmarshal(it, &m) != nil {
			continue // a name
		}
		for name, c := range m {
			if _, ok := servers[name]; !ok {
				servers[name] = c
				added = true
			}
		}
	}
	if !added {
		return dynamic
	}
	doc["mcpServers"] = servers
	b, err := json.Marshal(doc)
	if err != nil {
		return dynamic
	}
	return string(b)
}

// NoticeAgentSkills is the notice kind of a subagent's preloaded skills.
const NoticeAgentSkills = "agent_skills"

// agentSkillsNotice preloads a subagent's frontmatter skills into its
// context once, as Claude Code does: per skill, its loading metadata,
// then its content.
func (m *Module) agentSkillsNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if announced != "" || info.SessionID == "" {
		return "", announced, nil
	}
	sess, err := m.app.SessionGet(ctx, info.SessionID)
	if err != nil || sess.Config[application.ConfigAgentSkills] == "" {
		return "", announced, nil
	}
	snap := m.viewFor(ctx, sess.ID, sess.WorkspacePath, sess.Config, false)
	if snap == nil || snap.off {
		return "", "done", nil
	}
	var parts []string
	for _, name := range strings.Split(sess.Config[application.ConfigAgentSkills], ",") {
		name = strings.TrimPrefix(strings.TrimSpace(name), "/")
		if name == "" {
			continue
		}
		sk, isCommand, ok := m.loadable(sess.ID, snap, name)
		if !ok || isCommand {
			m.app.Logger().Warn("agents: a skill named in the agent definition was not found", "session", sess.ID, "skill", name)
			continue
		}
		prompt, err := extensions.SkillPromptWith(sk, "", snap.shellFor(m.shellRunner(ctx, sess.ID, info.TurnID, "", "skill:"+sk.Name, nil)))
		if err != nil {
			continue
		}
		parts = append(parts, skillLoadingMetadata(sk.Name)+"\n\n"+prompt)
	}
	return strings.Join(parts, "\n\n"), "done", nil
}

// skillLoadingMetadata is Claude Code's formatSkillLoadingMetadata.
func skillLoadingMetadata(name string) string {
	n := strings.ReplaceAll(name, "<", "&lt;")
	return "<command-message>" + n + "</command-message>\n<command-name>" + n + "</command-name>\n<skill-format>true</skill-format>"
}
