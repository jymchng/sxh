package tui

import (
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// AGENT-16 / OWN-118 (Claude Code 2.1.337's agent panel,
// docs/cc-parity/knowledge/14-tui.md "idle teammates"): a lead with one
// working teammate and four idle ones lists three of the idle ones and
// folds the fourth into `◯ 1 idle agent`. Enter on that row lists all of
// them, Esc folds them again and keeps the panel's focus, and a second
// Esc returns to the prompt. The working teammate keeps the idle rows
// from leaving (they leave 30 s after the last agent stopped).
func TestTeamIdleRowsFold(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal, "--agent-teams")
	submit(term, "e2e team-idle")
	f.d.WaitHeld("team-busy")
	defer f.d.Release("team-busy")

	s := term.WaitFor(harness.All("◯ 1 idle agent", "◯ busy", "Lead-read-idle-mail-marker."))
	term.Checkpoint("folded")
	if n := s.Count("◯ idle-"); n != 3 {
		t.Fatalf("%d idle teammates listed beside the fold row, want 3:\n%s", n, s.Framed())
	}
	if s.Contains("idle agents") {
		t.Fatalf("the fold row counts more than the one folded teammate:\n%s", s.Framed())
	}

	// ↓ to `main`, the working teammate, the three idle ones and the fold
	// row, the last row.
	for i := 0; i < 6; i++ {
		term.Send(harness.KeyDown)
	}
	s = term.WaitFor(harness.All("❯ ◯ 1 idle agent", "enter to expand"))
	if s.Contains("x to stop") || s.Contains("enter to view") {
		t.Fatalf("the fold row's hint is not `enter to expand` alone:\n%s", s.Framed())
	}

	term.Send(harness.KeyEnter)
	s = term.WaitFor(harness.All("enter to view · x to stop · esc to collapse", "◯ idle-a", "◯ idle-b", "◯ idle-c", "◯ idle-d"))
	term.Checkpoint("expanded")
	if s.Contains("idle agent") || s.Count("◯ idle-") != 4 {
		t.Fatalf("the expanded panel does not list the four idle teammates:\n%s", s.Framed())
	}

	term.Send(harness.KeyEsc)
	s = term.WaitFor(harness.All("❯ ◯ 1 idle agent", "enter to expand"))
	if s.Count("◯ idle-") != 3 {
		t.Fatalf("Esc did not fold the idle teammates again:\n%s", s.Framed())
	}
	term.Send(harness.KeyEsc)
	term.WaitFor(harness.All("  ◯ 1 idle agent", harness.Not("enter to expand")))
}
