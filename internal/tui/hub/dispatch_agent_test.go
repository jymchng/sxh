package hub

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/composer"
)

// OWN-129: a task that starts with the "@" of an agent the menu lists
// names the agent of its session; the task is the rest. Any other "@"
// stays in the text.
func TestDispatchAgent(t *testing.T) {
	h, _ := newHub(Options{CanSubmit: true})
	h.SetAgents([]composer.Mention{{Kind: composer.MentionAgent, Value: "agent-rev", Label: "rev"}, {Kind: composer.MentionAgent, Value: "agent-Explore"}})
	for _, c := range []struct{ text, agent, task string }{
		{"@rev fix the parser", "rev", "fix the parser"},
		{"@agent-rev fix the parser", "rev", "fix the parser"},
		{"@Explore  where is main", "Explore", "where is main"},
		{"@nosuch fix the parser", "", "@nosuch fix the parser"},
		{"@rev", "", "@rev"},
		{"@rev ", "", "@rev "},
		{"ask @rev to fix the parser", "", "ask @rev to fix the parser"},
		{"@reviewer fix it", "", "@reviewer fix it"},
	} {
		if agent, task := h.dispatchAgent(c.text); agent != c.agent || task != c.task {
			t.Errorf("%q: (%q, %q), want (%q, %q)", c.text, agent, task, c.agent, c.task)
		}
	}
}
