package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// The selection after a row leaves the list, as `claude agents` 2.1.337
// does (live, shell jobs; bundle `syncRows` and `clampFocus`): the row
// now at the same index of the list is selected, group headers counting
// as rows, and the last row when the list got shorter.

// selEntries is two working rows and three completed ones, in list
// order: Working w1 w2 (updated last first), Completed c3 c2 c1 (newest
// first).
func selEntries() []Entry {
	ago := func(d time.Duration) time.Time { return t0.Add(-d) }
	return []Entry{
		{SessionID: "w1", Name: "work one", Status: StatusRunning, TurnID: "t1", CreatedAt: ago(5 * time.Minute), UpdatedAt: ago(1 * time.Minute)},
		{SessionID: "w2", Name: "work two", Status: StatusRunning, TurnID: "t2", CreatedAt: ago(4 * time.Minute), UpdatedAt: ago(2 * time.Minute)},
		{SessionID: "c3", Name: "done three", Status: StatusIdle, LastActivityAt: ago(1 * time.Minute)},
		{SessionID: "c2", Name: "done two", Status: StatusIdle, LastActivityAt: ago(2 * time.Minute)},
		{SessionID: "c1", Name: "done one", Status: StatusIdle, LastActivityAt: ago(3 * time.Minute)},
	}
}

func selHub(t *testing.T, list []Entry) *Hub {
	t.Helper()
	h := New(Options{CanSubmit: true, CanApprove: true})
	h.SetOverview(list, "", t0, false)
	return h
}

// without drops the entries with the given ids.
func without(list []Entry, ids ...string) []Entry {
	var out []Entry
	for _, e := range list {
		keep := true
		for _, id := range ids {
			if e.SessionID == id {
				keep = false
			}
		}
		if keep {
			out = append(out, e)
		}
	}
	return out
}

const (
	hdrWorking   = headerKey + "running"
	hdrCompleted = headerKey + "idle"
)

// HUB-23: Ctrl+X twice, then the row leaves (Removed, as the app calls it
// after session.delete).
func TestHubSelectionAfterRemove(t *testing.T) {
	cases := []struct {
		name   string
		sel    string
		remove []string
		want   string
	}{
		{"a row with one below it in the group: the row below", "c3", []string{"c3"}, "c2"},
		{"the middle row: the row below", "c2", []string{"c2"}, "c1"},
		{"the last row of the list: the row above", "c1", []string{"c1"}, "c2"},
		{"the last row of a group with a group after it: that group's header", "w2", []string{"w2"}, hdrCompleted},
		{"the first row of a group: the next row", "w1", []string{"w1"}, "w2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := selHub(t, selEntries())
			e := env(term.Unicode)
			h.sel = c.sel
			if m := kx(h, e, "ctrl+x"); c.sel[0] == 'c' && m != nil {
				t.Fatalf("first ctrl+x on a finished row: %#v", m)
			}
			m, ok := find[DeleteIntent](kx(h, e, "ctrl+x"))
			if !ok || m.SessionID != c.sel {
				t.Fatalf("second ctrl+x: %#v", m)
			}
			h.Removed(c.remove...)
			if got := h.Selected(); got != c.want {
				t.Fatalf("selected %q, want %q", got, c.want)
			}
			// The overview that follows changes nothing.
			h.SetOverview(without(selEntries(), c.remove...), "", t0.Add(time.Second), false)
			if got := h.Selected(); got != c.want {
				t.Fatalf("after the overview: selected %q, want %q", got, c.want)
			}
		})
	}
}

// HUB-23: the only row of a group leaves with its header: the first row
// of the next group takes its index. The only row of the list leaves:
// the empty state.
func TestHubSelectionAfterRemoveOnlyRowOfGroup(t *testing.T) {
	list := without(selEntries(), "w2")
	h := selHub(t, list)
	h.sel = "w1" // rows: Working, w1, Completed, c3, c2, c1
	h.Selected()
	h.Removed("w1") // rows: Completed, c3, c2, c1
	if got := h.Selected(); got != "c3" {
		t.Fatalf("selected %q, want c3 (index 1)", got)
	}
	h.Removed("c3", "c2")
	if got := h.Selected(); got != "c1" {
		t.Fatalf("selected %q, want c1 (the last row)", got)
	}
	h.Removed("c1")
	out := plain(h.View(env(term.Unicode), 100, 30))
	if !strings.Contains(out, "nothing running") {
		t.Fatalf("no empty state:\n%s", out)
	}
}

// HUB-23: a row that leaves because another client removed it (the next
// overview no longer has it) moves the selection the same way, and a row
// that leaves above or below the selection does not move it off its row.
func TestHubSelectionWhenRowsLeaveOnRefresh(t *testing.T) {
	h := selHub(t, selEntries())
	h.sel = "c2"
	h.Selected()
	h.SetOverview(without(selEntries(), "c3"), "", t0.Add(time.Second), false) // a row above
	if got := h.Selected(); got != "c2" {
		t.Fatalf("a row above left: selected %q, want c2", got)
	}
	h.SetOverview(without(selEntries(), "c3", "c1"), "", t0.Add(2*time.Second), false) // a row below
	if got := h.Selected(); got != "c2" {
		t.Fatalf("a row below left: selected %q, want c2", got)
	}
	h.SetOverview(without(selEntries(), "c3", "c1", "c2"), "", t0.Add(3*time.Second), false) // the row itself, last of the list
	if got := h.Selected(); got != "w2" {
		t.Fatalf("the selected row left: selected %q, want w2 (the last row)", got)
	}
	// The first row of the list leaves while selected: the next one.
	h = selHub(t, selEntries())
	h.sel = "w1"
	h.Selected()
	h.SetOverview(without(selEntries(), "w1"), "", t0.Add(time.Second), false)
	if got := h.Selected(); got != "w2" {
		t.Fatalf("selected %q, want w2", got)
	}
}

// HUB-23: after such a move the selection stays at its index until the
// user selects a row (Claude Code follows no row then): a row leaving
// above moves it to the next row; an arrow key makes it follow again.
func TestHubSelectionStaysAtIndexUntilMoved(t *testing.T) {
	h := selHub(t, selEntries())
	e := env(term.Unicode)
	h.sel = "c3"
	h.Selected()
	h.Removed("c3") // rows: Working, w1, w2, Completed, c2, c1: index 4 is c2
	if got := h.Selected(); got != "c2" {
		t.Fatalf("selected %q, want c2", got)
	}
	h.SetOverview(without(selEntries(), "c3", "w1"), "", t0.Add(time.Second), false)
	if got := h.Selected(); got != "c1" {
		t.Fatalf("a row above left while at an index: selected %q, want c1 (index 4)", got)
	}
	kx(h, e, "up") // c2: the selection follows it again
	h.SetOverview(without(selEntries(), "c3", "w1", "w2"), "", t0.Add(2*time.Second), false)
	if got := h.Selected(); got != "c2" {
		t.Fatalf("after an arrow key the selection follows its row: %q, want c2", got)
	}
}

// HUB-23: Ctrl+X on a group header removes the group; the selection keeps
// the header's index: the next group's header, or the last row when the
// group was the last one.
func TestHubSelectionAfterGroupRemove(t *testing.T) {
	e := env(term.Unicode)
	h := selHub(t, selEntries())
	h.sel = "w1"
	kx(h, e, "ctrl+up") // the Working header
	if h.Selected() != hdrWorking {
		t.Fatalf("ctrl+up: %q", h.Selected())
	}
	kx(h, e, "ctrl+x")
	m, ok := find[DeleteManyIntent](kx(h, e, "ctrl+x"))
	if !ok || len(m.SessionIDs) != 2 {
		t.Fatalf("second ctrl+x on the header: %#v", m)
	}
	h.Removed(m.SessionIDs...)
	if got := h.Selected(); got != hdrCompleted {
		t.Fatalf("first group removed: selected %q, want the Completed header", got)
	}

	h = selHub(t, selEntries())
	h.sel = "c3"
	kx(h, e, "ctrl+up") // the Completed header
	kx(h, e, "ctrl+x")
	m, ok = find[DeleteManyIntent](kx(h, e, "ctrl+x"))
	if !ok || len(m.SessionIDs) != 3 {
		t.Fatalf("second ctrl+x on Completed: %#v", m)
	}
	h.Removed(m.SessionIDs...)
	if got := h.Selected(); got != "w2" {
		t.Fatalf("last group removed: selected %q, want w2 (the last row)", got)
	}
}

// HUB-23: a header reached because the row above it left offers no group
// action (Claude Code: no `ctrl+x to remove all`, and Ctrl+X does
// nothing) until the user selects it; Enter still folds the group.
func TestHubHeaderReachedByRemovalHasNoGroupAction(t *testing.T) {
	e := env(term.Unicode)
	h := selHub(t, selEntries())
	h.sel = "w2"
	h.Selected()
	h.Removed("w2")
	if got := h.Selected(); got != hdrCompleted {
		t.Fatalf("selected %q, want the Completed header", got)
	}
	out := plain(h.View(e, 120, 30))
	if !strings.Contains(out, "enter to collapse · ? for shortcuts") || strings.Contains(out, "remove all") {
		t.Fatalf("footer on a header reached by a removal:\n%s", out)
	}
	for i := 0; i < 2; i++ {
		if m := kx(h, e, "ctrl+x"); m != nil {
			t.Fatalf("ctrl+x #%d on that header: %#v", i+1, m)
		}
	}
	if out := plain(h.View(e, 120, 30)); strings.Contains(out, "again to remove") || strings.Contains(out, "to confirm") {
		t.Fatalf("the group is armed:\n%s", out)
	}
	// Selecting it (down, then up) brings the group action back.
	kx(h, e, "down")
	kx(h, e, "up")
	if out := plain(h.View(e, 120, 30)); !strings.Contains(out, "enter to collapse · ctrl+x to remove all · ? for shortcuts") {
		t.Fatalf("footer on a selected header:\n%s", out)
	}
	kx(h, e, "ctrl+x")
	if _, ok := find[DeleteManyIntent](kx(h, e, "ctrl+x")); !ok {
		t.Fatal("ctrl+x twice on the selected header did not remove the group")
	}
}

// HUB-23: the first Ctrl+X stops a working row, which stays in Working
// while armed (`stopped · ctrl+x again to remove`); when the arm ends it
// moves to Completed and the selection goes with it.
func TestHubArmedRowStaysInItsGroup(t *testing.T) {
	e := env(term.Unicode)
	h := selHub(t, selEntries())
	h.sel = "w1"
	if m, ok := find[StopIntent](kx(h, e, "ctrl+x")); !ok || m.SessionID != "w1" {
		t.Fatalf("first ctrl+x: %#v", m)
	}
	h.Stopped("w1", t0.Add(100*time.Millisecond))
	stopped := selEntries()
	stopped[0].Status, stopped[0].TurnID = StatusInterrupted, ""
	stopped[0].LastActivityAt = t0
	h.SetOverview(stopped, "", t0.Add(200*time.Millisecond), false)
	e.Now = t0.Add(300 * time.Millisecond)
	out := plain(h.View(e, 120, 30))
	wi, ci, ri := strings.Index(out, "  Working"), strings.Index(out, "  Completed"), strings.Index(out, "stopped · ctrl+x again to remove")
	if ri < wi || ri > ci {
		t.Fatalf("the armed row is not under Working:\n%s", out)
	}
	if !strings.Contains(out, "1 working · 4 completed") {
		t.Fatalf("counts line:\n%s", out)
	}
	e.Now = t0.Add(2200 * time.Millisecond) // 2 s after the stop: the arm ended
	out = plain(h.View(e, 120, 30))
	ci, ri = strings.Index(out, "  Completed"), strings.Index(out, "❯ ∙ work one")
	if ri < ci {
		t.Fatalf("the row did not move to Completed with the selection:\n%s", out)
	}
	if h.Selected() != "w1" {
		t.Fatalf("selected %q, want w1", h.Selected())
	}
}

// HUB-23: moving the selection ends a Ctrl+X arm (Claude Code disarms
// when the focus leaves the armed row).
func TestHubMovingDisarms(t *testing.T) {
	e := env(term.Unicode)
	h := selHub(t, selEntries())
	h.sel = "c3"
	kx(h, e, "ctrl+x")
	if out := plain(h.View(e, 120, 30)); !strings.Contains(out, "ctrl+x again to remove") {
		t.Fatalf("not armed:\n%s", out)
	}
	kx(h, e, "down")
	if out := plain(h.View(e, 120, 30)); strings.Contains(out, "again to remove") || strings.Contains(out, "to confirm") {
		t.Fatalf("the arm survived a move:\n%s", out)
	}
	// A press on the new row arms it; it does not remove.
	if m := kx(h, e, "ctrl+x"); m != nil {
		t.Fatalf("ctrl+x after a move: %#v", m)
	}
	kx(h, e, "up")
	if m := kx(h, e, "ctrl+x"); m != nil {
		t.Fatalf("back on the first row, the old arm is gone: %#v", m)
	}
}

// HUB-23: with the peek open the peek goes to the row that took the
// removed one's place (the app loads it), and closes when that is a
// group header.
func TestHubPeekFollowsRemoval(t *testing.T) {
	e := env(term.Unicode)
	h := selHub(t, selEntries())
	h.sel = "c3"
	kx(h, e, "space")
	if h.PeekOpen() != "c3" {
		t.Fatalf("peek: %q", h.PeekOpen())
	}
	kx(h, e, "ctrl+x")
	kx(h, e, "ctrl+x")
	h.Removed("c3")
	if h.Selected() != "c2" || h.PeekOpen() != "c2" {
		t.Fatalf("selected %q, peek %q, want c2", h.Selected(), h.PeekOpen())
	}
	if id := h.TakePeekWanted(); id != "c2" {
		t.Fatalf("peek to load: %q", id)
	}
	if id := h.TakePeekWanted(); id != "" {
		t.Fatalf("asked twice: %q", id)
	}

	// `/archive` in the peek reply: the row leaves, same rule.
	typeIn(h, e, "/archive")
	if m, ok := find[ArchiveIntent](kx(h, e, "enter")); !ok || m.SessionID != "c2" {
		t.Fatalf("/archive: %#v", m)
	}
	h.Removed("c2")
	if h.Selected() != "c1" || h.PeekOpen() != "c1" {
		t.Fatalf("after /archive: selected %q, peek %q, want c1", h.Selected(), h.PeekOpen())
	}

	// The peeked row is the last of its group: the selection lands on
	// the next header and the peek closes.
	h = selHub(t, selEntries())
	h.sel = "w2"
	kx(h, e, "space")
	h.Removed("w2")
	if h.Selected() != hdrCompleted || h.PeekOpen() != "" {
		t.Fatalf("selected %q, peek %q, want the Completed header and no peek", h.Selected(), h.PeekOpen())
	}
}

// HUB-23: pinned rows and the workspace view follow the same rule.
func TestHubSelectionAfterRemovePinnedAndWorkspaceView(t *testing.T) {
	e := env(term.Unicode)
	h := selHub(t, selEntries())
	h.sel = "c2"
	kx(h, e, "ctrl+t") // rows: Pinned, c2, Working, w1, w2, Completed, c3, c1
	if h.Selected() != "c2" {
		t.Fatalf("the selection did not follow the pinned row: %q", h.Selected())
	}
	h.Removed("c2") // rows: Working, w1, w2, Completed, c3, c1: index 1 is w1
	if got := h.Selected(); got != "w1" {
		t.Fatalf("pinned row removed: selected %q, want w1", got)
	}

	list := selEntries()
	for i := range list {
		list[i].WorkspacePath = "/ws/a"
		// The directory view lists by start time (Claude Code 2.1.358).
		list[i].CreatedAt = t0.Add(time.Duration(i-10) * time.Minute)
	}
	h = selHub(t, list)
	kx(h, e, "ctrl+s") // one group: w1 w2 c3 c2 c1
	h.sel = "w2"
	h.Selected()
	h.Removed("w2")
	if got := h.Selected(); got != "c3" {
		t.Fatalf("workspace view: selected %q, want c3", got)
	}
}
