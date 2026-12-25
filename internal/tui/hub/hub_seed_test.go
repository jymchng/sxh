package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Seed shows the rows the client read before the hub opened (OWN-121):
// they are on the first frame with no loading text, and the overview
// that follows is the first one for the notifications and the flashes,
// as when the hub opened empty.
func TestSeedShowsRowsAndIsNotAnOverview(t *testing.T) {
	h := New(Options{Intent: true, Motion: anim.MotionFull})
	now := time.Now()
	if !strings.Contains(plain(h.View(env(term.Unicode), 120, 40)), "Loading sessions from sxh-daemon…") {
		t.Fatal("a hub without rows does not say it is loading")
	}
	run := Entry{SessionID: "s1", Name: "fix the tests", NameSource: "user", Status: StatusRunning, TurnID: "t1", Intent: "fix the tests"}
	h.Seed([]Entry{run}, now, false)
	if !h.Seeded() {
		t.Fatal("Seeded() is false after Seed")
	}
	screen := plain(h.View(env(term.Unicode), 120, 40))
	if !strings.Contains(screen, "fix the tests") || strings.Contains(screen, "Loading sessions") || strings.Contains(screen, "refreshing…") {
		t.Fatalf("the seeded hub does not show its rows:\n%s", screen)
	}
	// The session started to wait between the client's rows and the
	// daemon's answer: seen for the first time, nothing is raised.
	wait := run
	wait.Status, wait.NeedsInput, wait.PendingApprovals, wait.Activity = StatusNeedsInput, true, 1, "approve Bash: ls"
	if n := overviewOf(h, now, wait); len(n) != 0 {
		t.Fatalf("the first overview after the seed notified: %+v", n)
	}
	if h.Seeded() {
		t.Fatal("Seeded() is true after an overview")
	}
	if len(h.flash) != 0 {
		t.Fatalf("the first overview after the seed flashed a row: %+v", h.flash)
	}
	// From there on, as ever.
	if n := overviewOf(h, now, run); len(n) != 0 {
		t.Fatalf("back to work notified: %+v", n)
	}
	if n := overviewOf(h, now, wait); len(n) != 1 || n[0].Type != NotifyNeedsInput {
		t.Fatalf("the second change did not notify: %+v", n)
	}
}
