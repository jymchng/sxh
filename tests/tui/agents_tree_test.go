package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// AGENT-37 (OWN-096, Claude Code 2.1.353 captures
// docs/cc-parity/captures/cc-2.1.353/agent-panel-tree): viewing a
// background agent lists the agents it started under its row as a tree
// (`├ `/`└ `), its own row without `(+N)`; viewing one of those lists
// its parent, itself and its siblings, and its own agents one level
// deeper. A coordinator starts three agents, the first of them two more.
func TestAgentPanelTree(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)
	defer f.d.Release("tree") // let the leaves finish
	submit(term, "e2e tree agents")
	term.WaitFor("Tree-agents-started.")

	// Main view: one row for the coordinator, `(+5)` for the agents below.
	term.WaitFor(func(s harness.Screen) bool {
		rows := agentTree(s)
		return len(rows) == 2 && strings.HasPrefix(rows[1], "  ◯ general-purpose (+5)  waiting on 3 subagents · Coordinate the kids · since ")
	})
	term.Checkpoint("agent-tree-main")

	// View the coordinator: its agents under it, K1 with `(+2)`.
	term.Send(harness.KeyDown)
	term.WaitFor(func(s harness.Screen) bool { return panelSel(s) == 0 })
	term.Send(harness.KeyDown)
	term.WaitFor("enter to view · x to stop")
	term.Send(harness.KeyEnter)
	term.WaitFor("Message @general-purpose")
	// The rule carries the viewed agent's description (Claude Code).
	term.WaitFor("Coordinate the kids ─")
	// Its opening prompt under `› From main`.
	term.WaitFor(func(s harness.Screen) bool {
		return hasLine(s, "› From main") && hasLine(s, "❯ e2e tree-parent go")
	})
	s := term.WaitFor(func(s harness.Screen) bool {
		rows := agentTree(s)
		return len(rows) == 5 &&
			strings.HasPrefix(rows[0], "  ◯ main") &&
			strings.HasPrefix(rows[1], "❯ ● general-purpose         waiting on 3 subagents · Coordinate the kids") &&
			strings.HasPrefix(rows[2], "  ├ ◯ general-purpose (+2)  waiting on 2 subagents · Building sxh binary") &&
			strings.HasPrefix(rows[3], "  ├ ◯ general-purpose       ") &&
			strings.HasPrefix(rows[4], "  └ ◯ general-purpose       ")
	})
	if !s.Contains("ctrl+x ctrl+k to stop all agents") {
		t.Fatalf("stop-all counts every running agent of the tree:\n%s", s.Framed())
	}
	term.Checkpoint("agent-tree-child")

	// View K1: the coordinator, K1 and its two agents two levels in, then
	// K1's siblings; six rows, five shown, then `↓ 1 more`.
	term.Send(harness.KeyDown)
	term.WaitFor(func(s harness.Screen) bool { return strings.HasPrefix(treeRow(s, 2), "❯ ├ ◯") })
	term.Send(harness.KeyEnter)
	term.WaitFor("Building sxh binary ─")
	// Its transcript knows from the tree that its agents run in the
	// background.
	term.WaitFor("2 background agents launched")
	term.WaitFor(func(s harness.Screen) bool {
		return hasLine(s, "› From another agent") && hasLine(s, "❯ e2e tree-kid one")
	})
	term.WaitFor(func(s harness.Screen) bool {
		rows := agentTree(s)
		return len(rows) == 7 && rows[6] == "  ↓ 1 more" &&
			strings.HasPrefix(rows[1], "  ◯ general-purpose      waiting on 3 subagents · Coordinate the kids") &&
			strings.HasPrefix(rows[2], "❯ ├ ● general-purpose    waiting on 2 subagents · Building sxh binary") &&
			strings.HasPrefix(rows[3], "    ├ ◯ general-purpose  ") &&
			strings.HasPrefix(rows[4], "    └ ◯ general-purpose  ") &&
			strings.HasPrefix(rows[5], "  ├ ◯ general-purpose    ")
	})
	term.Checkpoint("agent-tree-grandchild-parent")

	// Select a grandchild and open it: its ancestors and its sibling only.
	term.Send(harness.KeyDown)
	term.WaitFor(func(s harness.Screen) bool { return strings.HasPrefix(treeRow(s, 3), "❯   ├ ◯") })
	term.Send(harness.KeyEnter)
	term.WaitFor("Grand alpha work ─")
	term.WaitFor(func(s harness.Screen) bool {
		rows := agentTree(s)
		return len(rows) == 5 &&
			strings.HasPrefix(rows[1], "  ◯ general-purpose      waiting on 3 subagents · Coordinate the kids") &&
			strings.HasPrefix(rows[2], "  └ ◯ general-purpose    waiting on 2 subagents · Building sxh binary") &&
			strings.HasPrefix(rows[3], "❯   ├ ● general-purpose  ") &&
			strings.HasPrefix(rows[4], "    └ ◯ general-purpose  ")
	})
	term.Checkpoint("agent-tree-grandchild")

	// Back to main: one row again.
	for range 3 {
		term.Send(harness.KeyUp)
	}
	term.WaitFor(func(s harness.Screen) bool { return panelSel(s) == 0 })
	term.Send(harness.KeyEnter)
	term.WaitGone("Message @general-purpose")
	term.WaitFor(func(s harness.Screen) bool {
		rows := agentTree(s)
		return len(rows) == 2 && strings.Contains(rows[1], "general-purpose (+5)")
	})
}

// agentTree is the agent panel from its `main` row down: every row up to
// the first blank one.
func agentTree(s harness.Screen) []string {
	var out []string
	in := false
	for _, l := range strings.Split(s.String(), "\n") {
		t := strings.TrimRight(l, " ")
		if !in {
			if r := []rune(t); len(r) > 3 && (r[0] == '❯' || r[0] == ' ') && r[1] == ' ' && (r[2] == '◯' || r[2] == '●') && strings.HasPrefix(string(r[3:]), " main") {
				in = true
				out = append(out, t)
			}
			continue
		}
		if t == "" {
			break
		}
		out = append(out, t)
	}
	return out
}

// treeRow is row i of agentTree ("" when there is none).
func treeRow(s harness.Screen, i int) string {
	if rows := agentTree(s); i < len(rows) {
		return rows[i]
	}
	return ""
}
