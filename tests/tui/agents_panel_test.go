package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Agent panel (AGENT-06/07/08, owner request 2026-12-03, cc live capture
// 2026-12-03 and 2026-12-07): ↓ from the composer moves into the panel
// (`main`, then the agents), Enter views the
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

	// Claude Code 2.1.337: ↓ selects `main` first, then the agents.
	term.Send(harness.KeyDown)
	term.WaitFor(func(s harness.Screen) bool { return panelSel(s) == 0 && s.Contains("↑/↓ to select") })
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
			strings.HasPrefix(rows[2], "❯ ● general-purpose") && hasLine(s, "  ↑/↓ to select") &&
			!s.Contains("stop all agents") // Claude Code: the stop-all hint needs 90 columns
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

// hasLine reports a screen line that reads want, trailing blanks aside.
func hasLine(s harness.Screen, want string) bool {
	for _, l := range strings.Split(s.String(), "\n") {
		if strings.TrimRight(l, " ") == want {
			return true
		}
	}
	return false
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

// AGENT-02 (Claude Code parity): subagents run in the background by
// default. The model launches two agents without run_in_background, the
// parent turn ends at once, the idle session reads `Waiting for 2
// background agents to finish`, and when the children finish their
// notification turn runs and the line goes away.
func TestBackgroundAgentsByDefaultWaitingLine(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	released := false
	defer func() {
		if !released {
			f.d.Release("default-agents")
		}
	}()
	submit(term, "e2e default agents")
	term.WaitFor("Default-agents-launched.")
	s := term.WaitFor("Waiting for 2 background agents to finish")
	if rows := panelRows(s); len(rows) != 3 || !strings.Contains(rows[0], "main") {
		t.Fatalf("agent panel while the children run:\n%s", s.Framed())
	}
	term.Checkpoint("background-default-waiting")

	f.d.Release("default-agents")
	released = true
	// The notification turn (the script echoes it: "(fake) <notice>",
	// Claude Code's <task-notification> in its system notification frame).
	term.WaitFor("</task-notification>")
	term.WaitGone("Waiting for")
	term.Checkpoint("background-default-done")
}
