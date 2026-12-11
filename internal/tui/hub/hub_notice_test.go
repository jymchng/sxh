package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// viewAt draws the hub at t (the notices are a function of the clock).
func viewAt(h *Hub, at time.Time) string {
	e := env(term.Unicode)
	e.Now = at
	return plain(h.View(e, 100, 24))
}

// Owner report: "cannot archive (now: remove) the session you are attached to" never
// went away. Hub notices leave after Claude Code's 8 s (HRo), and the
// hub asks for a frame then.
func TestHubNoticeExpires(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CameFrom: "a", CameFromTitle: "idle one"})
	h.SetOverview(entries(), "", t0, false)
	h.Toast("cannot remove the session you are attached to", t0)
	const refusal = "cannot remove the session you are attached to"
	if !strings.Contains(viewAt(h, t0.Add(7*time.Second)), refusal) {
		t.Fatal("no refusal before 8 s")
	}
	if next := h.NextFrame(t0); !next.Equal(t0.Add(8 * time.Second)) {
		t.Fatalf("next frame %v, want the notice's end", next)
	}
	if strings.Contains(viewAt(h, t0.Add(8*time.Second)), refusal) {
		t.Fatal("the refusal is still shown after 8 s")
	}
	// The same from the app (Toast), and typing clears it at once, as in
	// Claude Code's agents view.
	h.Toast(refusal, t0)
	typeIn(h, e, "a")
	if strings.Contains(viewAt(h, t0), refusal) {
		t.Fatal("typing kept the notice")
	}
}

// HUB-12: Ctrl+X arms the row (Claude Code: its activity reads "ctrl+x
// again to remove" in the error colour, the footer "ctrl+x to confirm")
// for 2 s, with a frame asked for the end of the arm; a stop result while
// armed restarts it as "stopped · ctrl+x again to remove".
func TestHubArmNoticeFollowsTheArm(t *testing.T) {
	h, e := newHub(Options{})
	viewAt(h, t0) // the first view selects the first row
	sel := h.Selected()
	key(h, e, "ctrl+x")
	out := viewAt(h, t0.Add(1900*time.Millisecond))
	if !strings.Contains(out, "ctrl+x again to remove") || !strings.Contains(out, "ctrl+x to confirm") {
		t.Fatalf("no arm (sel %q):\n%s", sel, out)
	}
	if next := h.NextFrame(t0); next.IsZero() || next.After(t0.Add(2*time.Second)) {
		t.Fatalf("no frame for the end of the arm: %v", next)
	}
	if strings.Contains(viewAt(h, t0.Add(2*time.Second)), "again to remove") {
		t.Fatal("the arm outlived 2 s")
	}
	h.Stopped(sel, t0.Add(time.Second))
	if !strings.Contains(viewAt(h, t0.Add(2900*time.Millisecond)), "stopped · ctrl+x again to remove") {
		t.Fatal("no re-armed row after the stop")
	}
	if strings.Contains(viewAt(h, t0.Add(3*time.Second)), "again to remove") {
		t.Fatal("the re-armed row outlived the arm")
	}
	h.Stopped(sel, t0.Add(10*time.Second)) // the arm has lapsed: a plain result
	if out := viewAt(h, t0.Add(10*time.Second)); !strings.Contains(out, "stopped") || strings.Contains(out, "again to remove") {
		t.Fatalf("lapsed arm still offers the removal:\n%s", out)
	}
}

// Results queue behind the notice on screen instead of replacing it, a
// result ends a progress notice, and a newer dispatch failure folds into
// the older one.
func TestHubNoticeQueueAndFold(t *testing.T) {
	h, _ := newHub(Options{})
	h.Toast("archive failed: boom", t0)
	h.Toast("renamed", t0.Add(time.Second))
	if out := viewAt(h, t0.Add(time.Second)); !strings.Contains(out, "archive failed: boom") || strings.Contains(out, "renamed") {
		t.Fatalf("the newer result replaced the older one:\n%s", out)
	}
	if !strings.Contains(viewAt(h, t0.Add(8*time.Second)), "renamed") {
		t.Fatal("the queued result never showed")
	}
	if strings.Contains(viewAt(h, t0.Add(16*time.Second)), "renamed") {
		t.Fatal("the queued result did not leave")
	}
	h.now = t0.Add(20 * time.Second)
	h.progress("renaming…")
	if !strings.Contains(viewAt(h, t0.Add(time.Hour)), "renaming…") {
		t.Fatal("progress left before its result")
	}
	h.Toast("renamed", t0.Add(21*time.Second))
	if out := viewAt(h, t0.Add(21*time.Second)); strings.Contains(out, "renaming…") || !strings.Contains(out, "renamed") {
		t.Fatalf("the result did not end the progress:\n%s", out)
	}
	h.now = t0.Add(40 * time.Second)
	h.DispatchFailed("one", "first")
	h.DispatchFailed("two", "second")
	out := viewAt(h, t0.Add(40*time.Second))
	if !strings.Contains(out, "not dispatched: second") || strings.Contains(out, "first") || h.notes.Len() != 1 {
		t.Fatalf("dispatch failures did not fold (%d):\n%s", h.notes.Len(), out)
	}
}
