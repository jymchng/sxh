package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// D354-47: a reply typed for a row that leaves the list goes to no other
// session: the box closes on the first row, and the text is back when
// the row is (Claude Code 2.1.354, live, capture
// cc-2.1.354/agents-reply-row-gone). An empty reply box follows the
// selection to the next row; a re-sort moves neither.
func TestHubReplyWhenItsRowLeaves(t *testing.T) {
	h := selHub(t, selEntries())
	e := env(term.Unicode)
	h.sel = "c2"
	kx(h, e, "space")
	if !h.peekOpen || h.peekID != "c2" {
		t.Fatalf("peek open %v on %q", h.peekOpen, h.peekID)
	}
	for _, r := range "half" {
		kx(h, e, string(r))
	}
	busy := selEntries()
	busy[3].Status, busy[3].TurnID = StatusRunning, "t9" // c2 moves to Working
	h.SetOverview(busy, "", t0.Add(time.Second), false)
	if h.Selected() != "c2" || h.peekID != "c2" || h.Reply() != "half" {
		t.Fatalf("after a re-sort: selected %q, peek %q, reply %q", h.Selected(), h.peekID, h.Reply())
	}
	h.SetOverview(without(selEntries(), "c2"), "", t0.Add(2*time.Second), false)
	h.syncSel()
	if h.peekOpen || h.sel != hdrWorking || h.Reply() != "" {
		t.Fatalf("row gone: peek open %v on %q, selected %q, reply %q", h.peekOpen, h.peekID, h.sel, h.Reply())
	}
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "half") {
		t.Errorf("the reply moved elsewhere:\n%s", out)
	}
	// The row comes back: so does its reply.
	h.SetOverview(selEntries(), "", t0.Add(3*time.Second), false)
	h.sel = "c2"
	kx(h, e, "space")
	if h.peekID != "c2" || h.Reply() != "half" {
		t.Errorf("row back: peek %q, reply %q", h.peekID, h.Reply())
	}

	h = selHub(t, selEntries())
	h.sel = "c2"
	kx(h, e, "space")
	h.SetOverview(without(selEntries(), "c2"), "", t0.Add(time.Second), false)
	if h.Selected() != "c1" || !h.peekOpen || h.peekID != "c1" {
		t.Errorf("empty reply: selected %q, peek open %v on %q", h.Selected(), h.peekOpen, h.peekID)
	}
}
