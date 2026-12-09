package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// agentDescriptionLimit is Claude Code 2.1.337's limit on the custom
// agents' descriptions (Vg = 15000 tokens).
const agentDescriptionLimit = 15000

// Claude Code's "large-agent-descriptions" start-up warning: `Agent
// descriptions are over the 15k-token limit (~16.2k tokens)` with the
// hint `ask Claude to trim agent descriptions in .claude/agents/`, from
// agent.definitions.list's description_tokens.
func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		if m.o.Link == nil || m.s.ID() == "" || !m.gate(string(daemonlink.GateAgentDefinitions)) {
			return nil
		}
		link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
		return async(func() func(*Model) tea.Cmd {
			var res struct {
				DescriptionTokens int64 `json:"description_tokens"`
			}
			if link.Call(ctx, "agent.definitions.list", map[string]any{"session_id": sid}, &res) != nil || res.DescriptionTokens <= agentDescriptionLimit {
				return nil
			}
			return func(m *Model) tea.Cmd {
				m.addStartupWarning(agentDescriptionWarning(res.DescriptionTokens))
				return nil
			}
		})
	})
}

// agentDescriptionWarning is the warning's text.
func agentDescriptionWarning(tokens int64) string {
	return "Agent descriptions are over the " + ccTokens(agentDescriptionLimit) + "-token limit (~" + ccTokens(tokens) +
		" tokens) · ask Claude to trim agent descriptions in .claude/agents/"
}

// addStartupWarning adds w to the start-up warnings once.
func (m *Model) addStartupWarning(w string) {
	for _, x := range m.o.Warnings {
		if x == w {
			return
		}
	}
	m.o.Warnings = append(m.o.Warnings, w)
}
