package extmodule

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// guideFront is the order of Claude Code 2.1.351's bundled skills and
// its built-in plugin's skill (plugin-authoring) in its command list,
// which opens the guide's "Available custom skills" list; guideTail are
// its built-in prompt commands, which close it (parity harness
// guide.tui sub#1, 2026-12-18). The user's own commands and skills come
// between the two.
var (
	guideFront = []string{"deep-research", "dataviz", "update-config", "keybindings-help", "verify", "debug", "code-review", "simplify", "batch",
		"fewer-permission-prompts", "doctor", "loop", "claude-api", "workflow-authoring", "run", "run-skill-generator", "plugin-authoring"}
	guideTail = []ccprompt.GuideCommand{
		{Name: "init"},
		{Name: "statusline", Description: "Set up the status line"},
		{Name: "security-review"},
		{Name: "insights", Description: "Generate a report analyzing your " + ccprompt.Product + " sessions"},
		{Name: "team-onboarding", Description: "Help teammates ramp on " + ccprompt.Product + " with a guide from your usage"},
	}
)

// guideSetup lists a session's commands, skills, plugin ones and MCP
// servers for claude-code-guide's prompt (Claude Code 2.1.337's v7n
// getSystemPrompt: the prompt commands unique by name, MCP prompts
// without a description, the plugins' commands again, the MCP clients),
// in the order of Claude Code's command list (guideOrder).
func (m *Module) guideSetup(ctx context.Context, sessionID string) (skills, pluginSkills []ccprompt.GuideCommand, servers []string) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return nil, nil, nil
	}
	seen := map[string]bool{}
	add := func(name, desc, source string, kind extensions.Kind) {
		if seen[name] {
			return
		}
		seen[name] = true
		c := ccprompt.GuideCommand{Name: name, Description: desc, MCP: kind == extensions.KindMCPPrompt}
		skills = append(skills, c)
		if strings.HasPrefix(source, "plugin:") {
			pluginSkills = append(pluginSkills, c)
		}
	}
	for _, c := range snap.commands {
		add(c.Name, c.Description, c.Source, c.Kind)
	}
	// The bundled /code-review's description is the listing's: with the
	// filter sentence in a terminal session (withReviewDescription).
	for _, s := range m.withReviewDescription(ctx, agent.TurnInfo{SessionID: sessionID}, snap.skills) {
		add(s.Name, s.Description, s.Source, extensions.KindSkill)
	}
	for _, e := range snap.servers {
		servers = append(servers, e.cfg.Name)
	}
	return guideOrder(skills), pluginSkills, servers
}

// guideOrder puts the guide's list in the order of Claude Code's
// command list: its bundled skills (guideFront), the user's commands
// and skills in the daemon's order, then the built-in prompt commands
// (guideTail). /statusline, /insights and /team-onboarding are built-in
// commands of sxh that the daemon's snapshot does not hold: they are
// listed with Claude Code's descriptions.
func guideOrder(list []ccprompt.GuideCommand) []ccprompt.GuideCommand {
	if len(list) == 0 {
		return list
	}
	byName := map[string]ccprompt.GuideCommand{}
	for _, c := range list {
		byName[c.Name] = c
	}
	placed := map[string]bool{}
	out := make([]ccprompt.GuideCommand, 0, len(list)+len(guideTail))
	for _, n := range guideFront {
		if c, ok := byName[n]; ok {
			out, placed[n] = append(out, c), true
		}
	}
	for _, t := range guideTail {
		placed[t.Name] = true
	}
	for _, c := range list {
		if !placed[c.Name] {
			out = append(out, c)
		}
	}
	for _, t := range guideTail {
		if c, ok := byName[t.Name]; ok {
			out = append(out, c)
		} else if t.Description != "" {
			out = append(out, t)
		}
	}
	return out
}
