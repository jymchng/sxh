package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Idle teammates in the agent panel, as Claude Code 2.1.337 lists them
// (docs/cc-parity/knowledge/14-tui.md): the fold row and the rows that
// leave.

// mate starts a teammate at t0+after; idle ends its turn at t0+after.
func (f *fx) mate(name string, after time.Duration) {
	f.t.Helper()
	f.evAt(t0.Add(after), "subagent.started", map[string]any{"child_session_id": name, "description": "task " + name,
		"background": true, "teammate": true, "name": name, "team_name": "session-1"})
}

func (f *fx) idle(name string, after time.Duration) {
	f.t.Helper()
	f.evAt(t0.Add(after), "subagent.completed", map[string]any{"child_session_id": name, "status": "completed"})
}

// idleMates starts n teammates m1..mn and ends their turns at t0.
func idleMates(f *fx, n int) {
	for i := 1; i <= n; i++ {
		id := "m" + itoa(i)
		f.mate(id, 0)
		f.idle(id, 0)
	}
}

func ids(rows []*state.Subagent) string {
	var out []string
	for _, a := range rows {
		id := a.ChildID
		if IsFold(a) {
			id = "fold:" + itoa(FoldCount(a))
		}
		out = append(out, id)
	}
	return strings.Join(out, " ")
}

// TestPanelIdleFold: 3 idle teammates stay listed; from the fourth on
// they fold into one row where the first folded one was.
func TestPanelIdleFold(t *testing.T) {
	f := newFx(t)
	idleMates(f, 3)
	if got := ids(FoldIdle(PanelRows(f.s, ""), "", false)); got != "m1 m2 m3" {
		t.Fatalf("3 idle teammates: %s", got)
	}
	f.mate("m4", 0)
	f.idle("m4", 0)
	wantRows(t, panelAt(f, time.Second, 50, 5, "", -1),
		"  ● main",
		"  ◯ m1    task m1                           idle",
		"  ◯ m2    task m2                           idle",
		"  ◯ m3    task m3                           idle",
		"  ◯ 1 idle agent")
	f.mate("m5", 0)
	f.idle("m5", 0)
	f.agent("bg", "Explore", "Reading", 0, 0)
	rows := PanelRowsAt(f.s, "", t0.Add(time.Second))
	if got := ids(FoldIdle(rows, "", false)); got != "m1 m2 m3 fold:2 bg" {
		t.Fatalf("5 idle teammates and an agent: %s", got)
	}
	if got := ids(FoldIdle(rows, "", true)); got != "m1 m2 m3 m4 m5 bg" {
		t.Fatalf("expanded: %s", got)
	}
	if n := Foldable(rows, ""); n != 5 {
		t.Fatalf("Foldable = %d, want 5", n)
	}
	// The fold row counts for the window, not for the columns: the name
	// column stays as wide as `Explore`, whatever the fold row's text.
	wantRows(t, panelAt(f, time.Second, 50, 5, "", 4),
		"  ● main",
		"  ◯ m1       task m1                        idle",
		"  ◯ m2       task m2                        idle",
		"  ◯ m3       task m3                        idle",
		"❯ ◯ 2 idle agents",
		"  ◯ Explore  Reading                          1s")
}

// TestPanelIdleFoldExclusions: the viewed teammate, one with queued
// messages and a running one do not fold and do not count.
func TestPanelIdleFoldExclusions(t *testing.T) {
	f := newFx(t)
	idleMates(f, 5)
	// m2 is viewed: 4 foldable, m1 m3 m4 stay and m5 folds.
	rows := PanelRows(f.s, "m2")
	if got := ids(FoldIdle(rows, "m2", false)); got != "m1 m2 m3 m4 fold:1" {
		t.Fatalf("viewed teammate: %s", got)
	}
	if !Folded(rows, "m2", "m5") || Folded(rows, "m2", "m4") || Folded(rows, "m2", "m2") {
		t.Fatalf("Folded: m5 %v, m4 %v, m2 %v", Folded(rows, "m2", "m5"), Folded(rows, "m2", "m4"), Folded(rows, "m2", "m2"))
	}
	// m5 has a queued message: 3 foldable beside the viewed one, no fold.
	f.s.Agents().Get("m5").Queued = 1
	if got := ids(FoldIdle(rows, "m2", false)); got != "m1 m2 m3 m4 m5" {
		t.Fatalf("queued teammate: %s", got)
	}
	// Nothing viewed: m1 m2 m3 stay, m4 folds, m5 keeps its own row
	// after the fold row.
	if got := ids(FoldIdle(rows, "", false)); got != "m1 m2 m3 fold:1 m5" {
		t.Fatalf("queued teammate after the fold: %s", got)
	}
	got := panelAt(f, time.Second, 60, 5, "", -1)
	if !strings.HasSuffix(got[5], "idle · 1 queued") {
		t.Fatalf("queued status:\n%s", strings.Join(got, "\n"))
	}
	// m4 starts its next turn: it is no idle teammate.
	f.mate("m4", time.Second)
	if got := ids(FoldIdle(PanelRows(f.s, ""), "", false)); got != "m1 m2 m3 m4 m5" {
		t.Fatalf("running teammate: %s", got)
	}
}

// TestPanelIdleFoldWindow: the fold row is one row of the window of 5,
// and a narrow panel cuts it at the edge.
func TestPanelIdleFoldWindow(t *testing.T) {
	f := newFx(t)
	idleMates(f, 6)
	for _, id := range []string{"a", "b"} {
		f.agent(id, "Explore", "task "+id, 0, 0)
	}
	wantRows(t, panelAt(f, 5*time.Second, 40, 5, "", -1),
		"  ● main",
		"  ◯ m1       task m1              idle",
		"  ◯ m2       task m2              idle",
		"  ◯ m3       task m3              idle",
		"  ◯ 3 idle agents",
		"  ◯ Explore  task a                 5s",
		"  ↓ 1 more")
	wantRows(t, panelAt(f, 5*time.Second, 40, 5, "", 6),
		"  ● main                     ↑ 1 more",
		"  ◯ m2       task m2              idle",
		"  ◯ m3       task m3              idle",
		"  ◯ 3 idle agents",
		"  ◯ Explore  task a                 5s",
		"❯ ◯ Explore  task b                 5s",
		"")
	narrow := panelAt(f, 5*time.Second, 14, 5, "", 4)
	if narrow[4] != "❯ ◯ 3 idle …" { // cut inside the two-column margin
		t.Fatalf("narrow fold row: %q\n%s", narrow[4], strings.Join(narrow, "\n"))
	}
	for _, l := range narrow {
		if term.Width(l) > 14 {
			t.Fatalf("row wider than the panel: %q", l)
		}
	}
}

// TestPanelIdleHints: the fold row offers `enter to expand` alone; an
// idle teammate is stopped, not cleared; an expanded panel adds `esc to
// collapse` before stop-all.
func TestPanelIdleHints(t *testing.T) {
	f := newFx(t)
	idleMates(f, 4)
	f.agent("a", "Explore", "task a", 0, 0)
	f.agent("b", "Explore", "task b", 0, 0)
	const all = "ctrl+x ctrl+k"
	all4 := PanelRows(f.s, "")
	rows := FoldIdle(all4, "", false)
	if got := PanelHintFold(rows, 4, "", all, 120, 2, false); got != "enter to expand" {
		t.Errorf("fold row: %q", got)
	}
	if got := PanelHintFold(rows, 1, "", all, 120, 2, false); got != "enter to view · x to stop · ctrl+x ctrl+k to stop all agents" {
		t.Errorf("idle teammate: %q", got)
	}
	open := FoldIdle(all4, "", true)
	if got := PanelHintFold(open, 4, "", all, 120, 2, true); got != "enter to view · x to stop · esc to collapse · ctrl+x ctrl+k to stop all agents" {
		t.Errorf("expanded: %q", got)
	}
	if got := PanelHintFold(open, 4, "m4", all, 80, 2, true); got != "↑/↓ to select · esc to collapse" {
		t.Errorf("expanded, viewed row: %q", got)
	}
	if got := PanelHintFold(open, 0, "", all, 120, 2, true); got != "↑/↓ to select" {
		t.Errorf("expanded, main: %q", got)
	}
}

func hiddenIDs(h *IdleHidden, s *state.Session) string {
	var out []string
	for _, a := range s.Agents().All() {
		if h.Hidden(a) {
			out = append(out, a.ChildID)
		}
	}
	return strings.Join(out, " ")
}

// TestPanelIdleHide: an idle teammate's row leaves 30 s after it went
// idle.
func TestPanelIdleHide(t *testing.T) {
	f := newFx(t)
	f.mate("m1", 0)
	f.mate("m2", 0)
	var h IdleHidden
	h.Update(f.s, "", t0)
	f.idle("m1", 10*time.Second)
	f.idle("m2", 20*time.Second)
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	// m1 waited for m2 to stop: both leave 30 s after m2 did.
	if next := h.Next(f.s, "", at(21*time.Second)); !next.Equal(at(50 * time.Second)) {
		t.Fatalf("Next = %v, want t0+50s", next.Sub(t0))
	}
	h.Update(f.s, "", at(49*time.Second))
	if got := hiddenIDs(&h, f.s); got != "" {
		t.Fatalf("hidden at 49 s: %s", got)
	}
	h.Update(f.s, "", at(50*time.Second))
	if got := hiddenIDs(&h, f.s); got != "m1 m2" {
		t.Fatalf("hidden at 50 s: %q", got)
	}
	if next := h.Next(f.s, "", at(50*time.Second)); !next.IsZero() {
		t.Fatalf("Next after all left: %v", next.Sub(t0))
	}
}

// TestPanelIdleHidePostponed: while another agent runs the 30 s start
// again; a row that left stays away when others start, and comes back
// with the teammate's own next turn.
func TestPanelIdleHidePostponed(t *testing.T) {
	f := newFx(t)
	f.mate("m1", 0)
	f.mate("m2", 0)
	f.agent("bg", "Explore", "Reading", 0, 0)
	var h IdleHidden
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	h.Update(f.s, "", t0)
	f.idle("m1", 5*time.Second)
	f.idle("m2", 5*time.Second)
	// bg runs: nothing leaves, however long.
	h.Update(f.s, "", at(5*time.Minute))
	if got := hiddenIDs(&h, f.s); got != "" {
		t.Fatalf("hidden while an agent runs: %s", got)
	}
	if next := h.Next(f.s, "", at(5*time.Minute)); !next.IsZero() {
		t.Fatalf("Next while an agent runs: %v", next.Sub(t0))
	}
	f.evAt(at(6*time.Minute), "subagent.completed", map[string]any{"child_session_id": "bg", "status": "completed"})
	// m2 has a queued message, then background work: it is held.
	f.s.Agents().Get("m2").Queued = 1
	h.Update(f.s, "", at(6*time.Minute+29*time.Second))
	if got := hiddenIDs(&h, f.s); got != "" {
		t.Fatalf("hidden 29 s after the agent stopped: %s", got)
	}
	h.Update(f.s, "", at(6*time.Minute+30*time.Second))
	if got := hiddenIDs(&h, f.s); got != "m1" {
		t.Fatalf("hidden 30 s after the agent stopped: %q", got)
	}
	f.s.Agents().Get("m2").Queued = 0
	f.s.Agents().Get("m2").Shells = 1
	h.Update(f.s, "", at(10*time.Minute))
	if got := hiddenIDs(&h, f.s); got != "m1" {
		t.Fatalf("a teammate with a shell left: %q", got)
	}
	f.s.Agents().Get("m2").Shells = 0
	// m2 starts again: m1 stays away.
	f.mate("m2", 11*time.Minute)
	h.Update(f.s, "", at(11*time.Minute))
	if got := hiddenIDs(&h, f.s); got != "m1" {
		t.Fatalf("hidden after another teammate started: %q", got)
	}
	// m1's own next turn brings it back; idle again, it waits for m2.
	f.mate("m1", 12*time.Minute)
	f.idle("m1", 13*time.Minute)
	h.Update(f.s, "", at(20*time.Minute))
	if got := hiddenIDs(&h, f.s); got != "" {
		t.Fatalf("hidden after its own next turn: %q", got)
	}
	// The viewed teammate stays.
	f.idle("m2", 21*time.Minute)
	h.Update(f.s, "m1", at(22*time.Minute))
	if got := hiddenIDs(&h, f.s); got != "m2" {
		t.Fatalf("viewed teammate: %q", got)
	}
}

// TestPanelIdleHideAtAttach: a teammate already idle for more than 30 s
// when the client first sees it is not listed, whatever runs then.
func TestPanelIdleHideAtAttach(t *testing.T) {
	f := newFx(t)
	f.mate("old", 0)
	f.idle("old", time.Second)
	f.mate("new", 0)
	f.idle("new", 50*time.Second)
	f.agent("bg", "Explore", "Reading", 40*time.Second, 0)
	var h IdleHidden
	h.Update(f.s, "", t0.Add(time.Minute))
	if got := hiddenIDs(&h, f.s); got != "old" {
		t.Fatalf("hidden at attach: %q", got)
	}
	// A stopped teammate is no idle teammate: its row lingers as stopped.
	f.evAt(t0.Add(2*time.Minute), "subagent.completed", map[string]any{"child_session_id": "old", "status": "cancelled", "stopped_by": "user"})
	h.Update(f.s, "", t0.Add(2*time.Minute))
	if got := hiddenIDs(&h, f.s); got != "" {
		t.Fatalf("hidden after it was stopped: %q", got)
	}
	if !PanelListed(f.s.Agents().Get("old"), "", t0.Add(2*time.Minute+29*time.Second)) || PanelListed(f.s.Agents().Get("old"), "", t0.Add(2*time.Minute+30*time.Second)) {
		t.Fatal("a stopped teammate's row stays 30 s")
	}
}
