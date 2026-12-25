package hub

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// benchEntries is an overview of n finished sessions as a long-used
// daemon holds them (OWN-121, docs/perf/results/hub-open.md): named by
// their first prompt, with a result line; every fifth has two finished
// subagents, every tenth is archived (not listed), a few wait or work.
func benchEntries(n int) []Entry {
	words := []string{"fix", "build", "flaky", "test", "storage", "refactor", "parser", "add", "retry", "logic", "review", "docs", "migrate", "schema", "profile", "startup"}
	pick := func(i, k int) string {
		s := ""
		for j := range k {
			s += words[(i*7+j*3)%len(words)] + " "
		}
		return s
	}
	var out []Entry
	for i := range n {
		at := t0.Add(-time.Duration(i+1) * 7 * time.Minute)
		e := Entry{SessionID: fmt.Sprintf("ses-%04d", i), Name: pick(i, 3), NameSource: "auto", Intent: pick(i, 6) + "number " + fmt.Sprint(i) + ": details details details details details",
			Status: StatusIdle, TurnStatus: "COMPLETED", Activity: "(fake) " + pick(i+3, 5) + "number " + fmt.Sprint(i) + ": details details details details details details",
			LastActivityAt: at, UpdatedAt: at, CreatedAt: at.Add(-3 * time.Minute), WorkspacePath: "/home/u/ws", Kind: "primary"}
		switch {
		case i%10 == 9:
			e.Status, e.SessionStatus = StatusArchived, "ARCHIVED"
		case i == 3:
			e.Status, e.NeedsInput, e.PendingApprovals, e.TurnID, e.Activity = StatusNeedsInput, true, 1, "t3", "approve Bash: make"
		case i == 5:
			e.Status, e.TurnID, e.Activity = StatusRunning, "t5", "Reading go.mod"
		}
		if i%5 == 0 {
			e.Children = 2
			for c := range 2 {
				out = append(out, Entry{SessionID: fmt.Sprintf("ses-%04d-c%d", i, c), Name: "explore " + pick(i+c, 2), Kind: "subagent",
					ParentSessionID: e.SessionID, RootSessionID: e.SessionID, Depth: 1, Status: StatusIdle, TurnStatus: "COMPLETED", LastActivityAt: at, CreatedAt: at})
			}
		}
		out = append(out, e)
	}
	return out
}

func benchHub(n int) *Hub {
	h := New(Options{Intent: true, CanSubmit: true, CanApprove: true, Workspace: "/home/u/ws"})
	h.SetOverview(benchEntries(n), "", t0, false)
	return h
}

// One frame of the agents view with 300 sessions.
func BenchmarkHubView300(b *testing.B) {
	h, e := benchHub(300), env(term.Unicode)
	h.View(e, 120, 40)
	b.ReportAllocs()
	for b.Loop() {
		h.View(e, 120, 40)
	}
}

// A typed key and the frame that shows it, with 300 sessions.
func BenchmarkHubKey300(b *testing.B) {
	h, e := benchHub(300), env(term.Unicode)
	h.View(e, 120, 40)
	b.ReportAllocs()
	for b.Loop() {
		h.HandleKey(e, tea.KeyPressMsg{Code: 'x', Text: "x"})
		h.View(e, 120, 40)
		h.HandleKey(e, tea.KeyPressMsg{Code: tea.KeyBackspace})
		h.View(e, 120, 40)
	}
}

// A new overview with the same rows and the frame after it.
func BenchmarkHubOverview300(b *testing.B) {
	h, e := benchHub(300), env(term.Unicode)
	es := benchEntries(300)
	h.View(e, 120, 40)
	b.ReportAllocs()
	for b.Loop() {
		h.SetOverview(es, "", t0, false)
		h.View(e, 120, 40)
	}
}

// A frame of the agents view lists and sorts its rows once, however
// many readers it has (the selection, the list, the footer, the natural
// height), and a frame after the first computes no row label again:
// the work of a frame does not repeat (OWN-121; PERF-GUARD-01's kind of
// guard, on work done and not on time).
func TestHubFrameWorkDoesNotRepeat(t *testing.T) {
	h, e := benchHub(300), env(term.Unicode)
	rowBuilds = 0
	first := plain(h.View(e, 120, 40))
	if rowBuilds != 1 {
		t.Errorf("the first frame listed its rows %d times, want 1", rowBuilds)
	}
	if h.memo.misses == 0 {
		t.Fatal("the first frame computed no label: the guard measures nothing")
	}
	rowBuilds, h.memo.misses = 0, 0
	if again := plain(h.View(e, 120, 40)); again != first {
		t.Error("the second frame differs from the first")
	}
	if rowBuilds != 1 || h.memo.misses != 0 {
		t.Errorf("the second frame listed its rows %d times and computed %d labels, want 1 and 0", rowBuilds, h.memo.misses)
	}
	// Outside a frame nothing is kept: a key sees the rows as they are.
	if h.frame.on || h.frame.rows != nil {
		t.Error("the rows of a frame outlive it")
	}
	// A rename shows on the next frame (the kept answers are those of
	// texts, not of rows).
	es := benchEntries(300)
	for i := range es {
		if es[i].SessionID == "ses-0000" {
			es[i].Name, es[i].NameSource = "renamed by hand", "user"
		}
	}
	h.SetOverview(es, "", t0, false)
	if out := plain(h.View(e, 120, 40)); !strings.Contains(out, "renamed by hand") {
		t.Errorf("a renamed session keeps its old label:\n%s", out)
	}
}
