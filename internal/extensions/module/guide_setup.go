package extmodule

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/extensions"
)

// guideSetup lists a session's commands, skills, plugin ones and MCP
// servers for claude-code-guide's prompt (Claude Code 2.1.337's v7n
// getSystemPrompt: the prompt commands unique by name, MCP prompts
// without a description, the plugins' commands again, the MCP clients).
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
	for _, s := range snap.skills {
		add(s.Name, s.Description, s.Source, extensions.KindSkill)
	}
	for _, e := range snap.servers {
		servers = append(servers, e.cfg.Name)
	}
	return skills, pluginSkills, servers
}
