package tui

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// CMD-110: /clear looks like Claude Code 2.1.341's (2.1.358: without
// the "❯ /clear" row): after a turn that
// started a background shell, the screen keeps `1 shell · ↓ to manage`
// and shows no effort notice, the shell's call folds (`Ran 1 shell
// command`), and the agents view has one row for the session
// (`current session`, `1 awaiting input`, nothing under Completed).
func TestClearKeepsShellAndOneAgentsRow(t *testing.T) {
	f := newFixture(t, harness.DaemonOptions{Rules: []harness.Rule{harness.Allow("Bash")}})
	term := f.start(classic)
	submit(term, "e2e background")
	s := term.WaitFlat(backgroundDoneMark)
	if !s.Contains("Ran 1 shell command") || s.Contains("Running in the background") {
		t.Fatalf("the background call did not fold:\n%s", s.Framed())
	}
	waitIdle(term)
	term.WaitFor("1 shell · " + footerTasksUnfocus)
	// Let the start's effort notice go first.
	time.Sleep(11 * time.Second)

	submit(term, "/clear")
	term.WaitGone(backgroundDoneMark)
	// The shell moves to the new session (process.moved), then counts.
	s = term.WaitFor("1 shell · " + footerTasksUnfocus)
	// Claude Code 2.1.358 draws no "❯ /clear" row (OWN-122).
	if s.Contains("/clear") {
		t.Fatalf("after /clear:\n%s", s.Framed())
	}
	time.Sleep(2 * time.Second)
	s = term.WaitFor("1 shell")
	if s.Contains("· /effort") {
		t.Fatalf("effort notice after /clear:\n%s", s.Framed())
	}
	term.Checkpoint("after-clear")

	term.Send(harness.KeyLeft)
	s = term.WaitFor(hubPlaceholder)
	s = term.WaitFor("current session")
	if s.Contains("completed") || s.Contains("e2e background") || !s.Contains("1 awaiting input") {
		t.Fatalf("agents view after /clear:\n%s", s.Framed())
	}
	term.Checkpoint("agents-after-clear")
}
