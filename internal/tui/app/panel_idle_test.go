package app

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/hub"
)

// Idle teammates in the agent panel (Claude Code 2.1.337,
// docs/cc-parity/knowledge/14-tui.md): the fold row, expanding and
// collapsing it, the selection, and the rows that leave after 30 s.

func mateStart(f *fixture, name string) {
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": name, "description": "task " + name,
		"background": true, "teammate": true, "name": name, "team_name": "session-1", "depth": 1, "run": 1}))
}

func mateIdle(f *fixture, name string) {
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": name, "status": "completed"}))
}

// idleTeam starts n teammates m1..mn and ends their turns.
func idleTeam(f *fixture, n int) {
	for i := 1; i <= n; i++ {
		mateStart(f, "m"+strconv.Itoa(i))
	}
	for i := 1; i <= n; i++ {
		mateIdle(f, "m"+strconv.Itoa(i))
	}
}

// tallFixture is a screen tall enough for the panel's window of 5.
func tallFixture(t *testing.T) *fixture {
	f := tui5Fixture(t)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	return f
}

func panelIDs(f *fixture) string {
	var out []string
	for _, a := range f.m.panelRows() {
		id := a.ChildID
		if hub.IsFold(a) {
			id = "fold:" + strconv.Itoa(hub.FoldCount(a))
		}
		out = append(out, id)
	}
	return strings.Join(out, " ")
}

func wantPanel(t *testing.T, f *fixture, want string) {
	t.Helper()
	if got := panelIDs(f); got != want {
		t.Fatalf("panel rows: %q, want %q\n%s", got, want, f.screen())
	}
}

func wantSel(t *testing.T, f *fixture, row int) {
	t.Helper()
	f.screen() // the selection is settled when the panel is drawn
	fo := f.m.focus()
	if fo == nil || fo.Pill != hub.PillAgents || fo.Row != row {
		t.Fatalf("focus %+v, want the panel's row %d\n%s", fo, row, f.screen())
	}
}

// TestPanelIdleFoldKeys: Enter on `N idle agents` lists them and the
// selection stays on the first of them; Esc folds them again with the
// focus kept; x on the fold row does nothing.
func TestPanelIdleFoldKeys(t *testing.T) {
	f := tallFixture(t)
	idleTeam(f, 5)
	wantPanel(t, f, "m1 m2 m3 fold:2")
	f.has("◯ 2 idle agents")
	f.lacks("task m4")
	for i := 0; i < 5; i++ {
		f.key("down")
	}
	wantSel(t, f, 4)
	f.has("❯ ◯ 2 idle agents", "enter to expand")
	f.lacks("to view")
	f.key("x")
	wantSel(t, f, 4)
	if n := len(f.link.CallsTo("agent.cancel")); n != 0 {
		t.Fatalf("x on the fold row stopped %d agents", n)
	}
	wantPanel(t, f, "m1 m2 m3 fold:2")

	f.key("enter")
	wantPanel(t, f, "m1 m2 m3 m4 m5")
	wantSel(t, f, 4)
	f.has("task m4", "enter to view · x to stop · esc to collapse")
	f.lacks("idle agents")
	f.key("down")
	wantSel(t, f, 5)

	// Esc folds again: m5, the selected one, is folded, so the selection
	// goes to the fold row, and the panel keeps the focus.
	f.key("esc")
	wantPanel(t, f, "m1 m2 m3 fold:2")
	wantSel(t, f, 4)
	f.has("enter to expand")
	// A second Esc leaves the panel.
	f.key("esc")
	if f.m.focus() != nil {
		t.Fatalf("Esc on a folded panel keeps the focus: %+v", f.m.focus())
	}
}

// TestPanelIdleCollapseOnLeave: leaving the panel folds the teammates
// again; Esc on an expanded panel that no longer folds leaves it.
func TestPanelIdleCollapseOnLeave(t *testing.T) {
	f := tallFixture(t)
	idleTeam(f, 4)
	for i := 0; i < 5; i++ {
		f.key("down")
	}
	f.key("enter")
	wantPanel(t, f, "m1 m2 m3 m4")
	// ↑ past `main` returns to the composer.
	for i := 0; i < 5; i++ {
		f.key("up")
	}
	if f.m.focus() != nil {
		t.Fatalf("focus %+v after leaving the panel", f.m.focus())
	}
	wantPanel(t, f, "m1 m2 m3 fold:1")
	f.has("◯ 1 idle agent")
	f.lacks("idle agents")

	// Expanded again; m4 starts a turn, so 3 are left to fold: no `esc
	// to collapse`, and Esc leaves the panel.
	for i := 0; i < 5; i++ {
		f.key("down")
	}
	f.key("enter")
	f.has("esc to collapse")
	mateStart(f, "m4")
	f.lacks("esc to collapse")
	f.key("esc")
	if f.m.focus() != nil {
		t.Fatalf("Esc with 3 idle teammates keeps the focus: %+v", f.m.focus())
	}
}

// TestPanelIdleSelectionFollows: when rows change, the selection stays
// on the selected agent; when that agent folds, on the fold row.
func TestPanelIdleSelectionFollows(t *testing.T) {
	f := tallFixture(t)
	// A running agent: no idle row leaves during the test.
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "bg", "description": "Reading", "subagent_type": "Explore", "background": true, "depth": 1, "run": 1}))
	for _, id := range []string{"m1", "m2", "m3", "m4", "m5"} {
		mateStart(f, id)
	}
	for _, id := range []string{"m1", "m2", "m3"} {
		mateIdle(f, id)
	}
	for i := 0; i < 7; i++ {
		f.key("down")
	}
	wantSel(t, f, 6) // m5, running
	mateIdle(f, "m4")
	wantPanel(t, f, "bg m1 m2 m3 fold:1 m5")
	wantSel(t, f, 6)
	// m5 goes idle and folds: the selection is on the fold row.
	mateIdle(f, "m5")
	wantPanel(t, f, "bg m1 m2 m3 fold:2")
	wantSel(t, f, 5)
	// m1 starts again: m4 is the third listed one and m5 alone folds;
	// the selection stays on the fold row.
	mateStart(f, "m1")
	wantPanel(t, f, "bg m1 m2 m3 m4 fold:1")
	wantSel(t, f, 6)
	mateIdle(f, "m1")
	wantPanel(t, f, "bg m1 m2 m3 fold:2")
	wantSel(t, f, 5)
	f.key("up")
	f.key("up")
	wantSel(t, f, 3) // m2
	// m1 is stopped and its row leaves 30 s later: the selection is
	// still on m2, one row up.
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "m1", "status": "cancelled", "stopped_by": "user"}))
	wantPanel(t, f, "bg m1 m2 m3 m4 fold:1")
	wantSel(t, f, 3)
	f.advance(31 * time.Second)
	wantPanel(t, f, "bg m2 m3 m4 fold:1")
	wantSel(t, f, 2)
}

// TestPanelIdleStop: x on an idle teammate stops it (agent.cancel); the
// stopped row then leaves as other stopped rows do.
func TestPanelIdleStop(t *testing.T) {
	f := tallFixture(t)
	f.route(router{"agent.cancel": okv(map[string]any{})})
	idleTeam(f, 2)
	f.key("down")
	f.key("down")
	f.has("enter to view · x to stop")
	f.lacks("x to clear")
	f.key("x")
	if p := f.lastCall("agent.cancel"); p["session_id"] != "m1" {
		t.Fatalf("agent.cancel %+v", p)
	}
	wantPanel(t, f, "m1 m2")
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "m1", "status": "cancelled", "stopped_by": "user"}))
	f.has("stopped", "x to clear")
	f.advance(29 * time.Second)
	wantPanel(t, f, "m1 m2")
	f.advance(time.Second)
	wantPanel(t, f, "")
}

// TestPanelIdleHide: a row leaves 30 s after the teammate went idle,
// later while another agent runs, and stays away until the teammate's
// own next turn. The fold row is no agent for the footer's counts.
func TestPanelIdleHide(t *testing.T) {
	f := tallFixture(t)
	idleTeam(f, 5)
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "bg", "description": "Reading", "subagent_type": "Explore", "background": true, "depth": 1, "run": 1}))
	wantPanel(t, f, "m1 m2 m3 fold:2 bg")
	if got := len(f.m.panelAgents()); got != 4 {
		t.Fatalf("panelAgents lists %d rows, want 4 (no fold row)", got)
	}
	if f.m.pillText() != "" {
		t.Fatalf("pill %q", f.m.pillText())
	}
	f.advance(5 * time.Minute)
	wantPanel(t, f, "m1 m2 m3 fold:2 bg") // bg runs: nothing leaves
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "bg", "status": "completed"}))
	f.advance(29 * time.Second)
	wantPanel(t, f, "m1 m2 m3 fold:2")
	// The deadline wakes the screen at the moment the rows leave.
	asked := false
	for _, fn := range deadlineHooks {
		asked = asked || fn(f.m).Equal(f.m.now.Add(time.Second))
	}
	if !asked {
		t.Fatal("no deadline at the moment the rows leave")
	}
	f.advance(time.Second)
	wantPanel(t, f, "")
	f.lacks("idle")

	// Another agent starts: the rows stay away. m2's own turn brings m2
	// back, alone.
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "bg2", "description": "Reading", "subagent_type": "Explore", "background": true, "depth": 1, "run": 1}))
	wantPanel(t, f, "bg2")
	mateStart(f, "m2")
	wantPanel(t, f, "m2 bg2")
	mateIdle(f, "m2")
	f.advance(time.Hour)
	wantPanel(t, f, "m2 bg2") // held while bg2 runs
}
