package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// The agent panel's tree while a background agent is viewed, against
// Claude Code 2.1.353 (docs/cc-parity/captures/cc-2.1.353/agent-panel-tree,
// AGENT-37): a coordinator P started four agents K1…K4, and K1 two more,
// G1 and G2.

func treeFx(t *testing.T) *fx {
	f := newFx(t)
	u := &state.TokenUsage{InputTokens: 100, OutputTokens: 10}
	node := func(id, desc string, after time.Duration, kids ...state.TreeNode) state.TreeNode {
		return state.TreeNode{SessionID: id, Kind: "subagent", Status: state.AgentRunning, Description: desc,
			SubagentType: "general-purpose", Background: true, Usage: u, CreatedAt: t0.Add(after), Children: kids}
	}
	f.s.SeedTree(state.TreeNode{SessionID: "S1", Children: []state.TreeNode{
		node("P", "Coordinate the kids", 0,
			node("K1", "Building sxh binary", 2*time.Second,
				node("G1", "Grand alpha work", 4*time.Second),
				node("G2", "Grand beta work", 4*time.Second)),
			node("K2", "Searching auth code", 2*time.Second),
			node("K3", "Editing agent panel", 2*time.Second),
			node("K4", "Running keybinding tests", 2*time.Second)),
	}})
	return f
}

// treePanel renders the panel at t0+37s, 120 columns, as the app does.
func treePanel(f *fx, viewing string, sel int) []string {
	e := env(term.Unicode)
	e.Now = t0.Add(37 * time.Second)
	ps := f.s
	var path []string
	if viewing != "" {
		path = ps.Agents().PathTo(viewing)
	}
	keep := ""
	if len(path) > 0 {
		keep = path[0]
	}
	top := PanelRowsAt(ps, keep, e.Now)
	var rows []*state.Subagent
	var tree PanelTree
	if len(path) == 0 {
		rows = top
	} else {
		rows, tree = PanelTreeRows(top, path, ps.Agents().Below, e.Now)
	}
	out := PanelViewTree(e, rows, tree, 120, 5, viewing, "main", sel, nil)
	for i, l := range out {
		out[i] = strings.TrimRight(stripANSI(l), " ")
	}
	return out
}

// row is a panel row whose status ends two columns from the right edge
// of 120 columns.
func row(left, stat string) string {
	return left + strings.Repeat(" ", 118-term.Width(left)-term.Width(stat)) + stat
}

const st37, st35, st33 = "37s · ↓ 110 tokens", "35s · ↓ 110 tokens", "33s · ↓ 110 tokens"

// TestPanelTreeMainView: capture cc-01-main: one row for the
// coordinator with `(+6)` (every agent below it).
func TestPanelTreeMainView(t *testing.T) {
	f := treeFx(t)
	wantRows(t, treePanel(f, "", -1),
		"  ● main",
		row("  ◯ general-purpose (+6)  Coordinate the kids", st37),
	)
}

// TestPanelTreeViewChild: captures cc-04-view-child, cc-05: viewing the
// coordinator lists its agents under it with `├ `/`└ `; its own row
// loses `(+6)`, K1 keeps `(+2)`; the name column grows two columns for
// the connector so the activity column stays aligned.
func TestPanelTreeViewChild(t *testing.T) {
	f := treeFx(t)
	wantRows(t, treePanel(f, "P", 1),
		"  ◯ main",
		row("❯ ● general-purpose         Coordinate the kids", st37),
		row("  ├ ◯ general-purpose (+2)  Building sxh binary", st35),
		row("  ├ ◯ general-purpose       Searching auth code", st35),
		row("  ├ ◯ general-purpose       Editing agent panel", st35),
		row("  └ ◯ general-purpose       Running keybinding tests", st35),
	)
}

// TestPanelTreeViewGrandchildParent: captures cc-06-view-kid1 and
// cc-07-scrolled-bottom: viewing K1 lists its parent, K1 and its own
// agents two levels in (`    ├ `), then K1's siblings; five rows then
// `↓ N more`. Scrolled down, a row whose parent left the window has no
// connector and the full name column.
func TestPanelTreeViewGrandchildParent(t *testing.T) {
	f := treeFx(t)
	wantRows(t, treePanel(f, "K1", 2),
		"  ◯ main",
		row("  ◯ general-purpose      Coordinate the kids", st37),
		row("❯ ├ ● general-purpose    Building sxh binary", st35),
		row("    ├ ◯ general-purpose  Grand alpha work", st33),
		row("    └ ◯ general-purpose  Grand beta work", st33),
		row("  ├ ◯ general-purpose    Searching auth code", st35),
		"  ↓ 2 more",
	)
	wantRows(t, treePanel(f, "K1", 6),
		"  ◯ main"+strings.Repeat(" ", 117-term.Width("  ◯ main")-term.Width("↑ 1 more"))+"↑ 1 more",
		row("  ● general-purpose      Building sxh binary", st35),
		row("    ├ ◯ general-purpose  Grand alpha work", st33),
		row("    └ ◯ general-purpose  Grand beta work", st33),
		row("  ◯ general-purpose      Searching auth code", st35),
		row("❯ ◯ general-purpose      Editing agent panel", st35),
		"  ↓ 1 more",
	)
}

// TestPanelTreeViewGrandchild: capture cc-09-view-grandkid: viewing G1
// lists its ancestors and its siblings only; the coordinator's other
// agents are not listed.
func TestPanelTreeViewGrandchild(t *testing.T) {
	f := treeFx(t)
	wantRows(t, treePanel(f, "G1", 3),
		"  ◯ main",
		row("  ◯ general-purpose      Coordinate the kids", st37),
		row("  └ ◯ general-purpose    Building sxh binary", st35),
		row("❯   ├ ● general-purpose  Grand alpha work", st33),
		row("    └ ◯ general-purpose  Grand beta work", st33),
	)
}

// TestPanelTreeFinishedPath: capture cc-11-after-kids-done: finished
// agents leave, but the viewed one and its ancestors stay listed.
func TestPanelTreeFinishedPath(t *testing.T) {
	f := treeFx(t)
	u := &state.TokenUsage{InputTokens: 100, OutputTokens: 10}
	done := func(id, desc string, kids ...state.TreeNode) state.TreeNode {
		return state.TreeNode{SessionID: id, Kind: "subagent", Status: state.AgentCompleted, Description: desc,
			SubagentType: "general-purpose", Background: true, Usage: u, CreatedAt: t0, UpdatedAt: t0.Add(20 * time.Second), Children: kids}
	}
	f.s.SeedTree(state.TreeNode{SessionID: "S1", Children: []state.TreeNode{
		done("P", "Coordinate the kids",
			done("K1", "Building sxh binary", done("G1", "Grand alpha work"), done("G2", "Grand beta work")),
			done("K2", "Searching auth code")),
	}})
	got := treePanel(f, "K1", 2)
	wantRows(t, got,
		"  ◯ main",
		row("  ◯ general-purpose    Coordinate the kids", "20s · ↓ 110 tokens"),
		row("❯ └ ● general-purpose  Building sxh binary", "18s · ↓ 110 tokens"),
	)
}

// TestPanelTreeStopAllCountsTheTree: capture cc-03-sel-child: one row
// for main's only child, but seven agents run: stop-all is offered.
func TestPanelTreeStopAllCountsTheTree(t *testing.T) {
	f := treeFx(t)
	rows := PanelRows(f.s, "")
	if got := PanelHint(rows, 1, "", "ctrl+x ctrl+k", 120); got != HintChild {
		t.Fatalf("rows only: %q", got)
	}
	if got := PanelHintRunning(rows, 1, "", "ctrl+x ctrl+k", 120, 7); got != HintChild+" · ctrl+x ctrl+k to stop all agents" {
		t.Fatalf("tree: %q", got)
	}
}
