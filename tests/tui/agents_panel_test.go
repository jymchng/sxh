package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Agent panel (AGENT-06/07/08, owner request 2026-12-03, cc live capture
// 2026-12-03): ↓ from the composer moves into the panel, Enter views the
// selected agent and the panel stays below the footer with `main` and the
// other agent, the focus staying on the opened row; ↑ to `main` and Enter
// return to the main conversation.
func TestAgentPanelStaysInChildView(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	defer f.d.Release("panel") // let the held children finish
	submit(term, "e2e panel agents")
	term.WaitFor("Panel-agents-started.")
	term.WaitFor(func(s harness.Screen) bool { return len(panelRows(s)) == 3 })

	term.Send(harness.KeyDown)
	term.WaitFor("enter to view · x to stop")
	term.Send(harness.KeyDown)
	term.WaitFor(func(s harness.Screen) bool { return panelSel(s) == 2 })
	term.Send(harness.KeyEnter)

	// The second agent is viewed; the panel stays with main and the other
	// agent, and the focus stays on the opened row.
	s := term.WaitFor("Message @general-purpose")
	s = term.WaitFor(func(s harness.Screen) bool {
		rows := panelRows(s)
		return len(rows) == 3 && strings.Contains(rows[0], "◯ main") && strings.Contains(rows[1], "◯ general-purpose") &&
			strings.HasPrefix(rows[2], "❯ ● general-purpose") && s.Contains("↑/↓ to select · ctrl+x ctrl+k to stop all agents")
	})
	term.Checkpoint("agent-panel-child")

	term.Send(harness.KeyUp)
	term.Send(harness.KeyUp)
	s = term.WaitFor(func(s harness.Screen) bool { return panelSel(s) == 0 })
	if !s.Contains("↑/↓ to select · enter to view") || !strings.HasPrefix(panelRows(s)[0], "❯ ◯ main") {
		t.Fatalf("the selection on main while a child is viewed:\n%s", s.Framed())
	}
	term.Send(harness.KeyEnter)
	term.WaitGone("Message @general-purpose")
	s = term.WaitFor(func(s harness.Screen) bool {
		rows := panelRows(s)
		return len(rows) == 3 && strings.HasPrefix(rows[0], "❯ ● main")
	})
	if !s.Contains("Panel-agents-started.") {
		t.Fatalf("not back on the main conversation:\n%s", s.Framed())
	}
	term.Checkpoint("agent-panel-main")
	// ↑ from main gives the focus back to the composer.
	term.Send(harness.KeyUp)
	term.WaitFor(func(s harness.Screen) bool { return panelSel(s) == -1 && strings.Contains(panelRows(s)[0], "● main") })
}

// panelRows are the agent panel's rows: `main` and the agents (marker
// column, `◯`/`●`, name), in screen order.
func panelRows(s harness.Screen) []string {
	var out []string
	for _, l := range strings.Split(s.String(), "\n") {
		if r := []rune(l); len(r) > 3 && (r[0] == '❯' || r[0] == ' ') && r[1] == ' ' && (r[2] == '◯' || r[2] == '●') && r[3] == ' ' {
			out = append(out, l)
		}
	}
	return out
}

// panelSel is the index of the selected panel row (-1: none).
func panelSel(s harness.Screen) int {
	for i, r := range panelRows(s) {
		if strings.HasPrefix(r, "❯") {
			return i
		}
	}
	return -1
}
