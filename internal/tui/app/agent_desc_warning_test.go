package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Claude Code 2.1.337's "large-agent-descriptions" start-up warning,
// past 15,000 tokens of custom agent descriptions; none below it.
func TestAgentDescriptionsWarning(t *testing.T) {
	for _, tc := range []struct {
		tokens int
		want   bool
	}{{16234, true}, {15000, false}} {
		f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
			l.Handle("agent.definitions.list", func(any) (any, error) {
				return map[string]any{"definitions": []any{}, "description_tokens": tc.tokens}, nil
			})
		}, "agent_definitions")
		f.send(tea.WindowSizeMsg{Width: 200, Height: 30})
		const text = "Agent descriptions are over the 15k-token limit (~16.2k tokens) · ask Claude to trim agent descriptions in .claude/agents/"
		if tc.want {
			f.mustContain(text)
		} else {
			f.mustNotContain("Agent descriptions are over")
		}
	}
}
