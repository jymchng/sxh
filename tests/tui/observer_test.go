package tui

import (
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Scenario 14 (observer): a TUI attached as observer reads the session
// but cannot submit prompts or decide approvals, and never reports a
// daemon denial as success.
func TestObserverCannotSubmit(t *testing.T) {
	harness.Require(t)
	if !tuiHasFlag(t, "role") {
		todo(t, "TUI --role flag",
			"sxh-tui always attaches as approver (cmd/sxh-tui/main.go); the observer UI "+
				"(disabled composer, read-only warning row, inert permission pane) exists in "+
				"internal/tui but cannot be selected from the command line. Needs `--role observer`.")
	}
	f := newFixture(t)
	owner := f.start(normal)
	id := f.sessionID()

	obs := f.openLabelled("observer", classic, append(resumeArgs(id), observerArgs()...)...)
	obs.WaitFor(readOnly)
	obs.WaitModes("raw mode on the alternate screen", func(m harness.Modes) bool { return m.AltScreen && !m.Cooked })
	f.connected(obs)
	obs.Checkpoint("observer")

	// Typing and Enter never start a turn.
	obs.Type("e2e hello")
	obs.Send(harness.KeyEnter)
	obs.WaitStable()
	if n := len(f.turnStatuses(id)); n != 0 {
		t.Fatalf("the observer started %d turn(s)", n)
	}

	// The owner's approval prompt is visible to the observer, but its
	// keys decide nothing.
	askShell(t, owner)
	obs.WaitFor(permissionQuestion)
	obs.Send(harness.KeyEnter)
	obs.WaitStable()
	if n := len(f.approvals(id, "PENDING")); n != 1 {
		t.Fatalf("after the observer pressed Enter: %d pending approvals, want 1", n)
	}
	if s := obs.Screen(); approvedByPeer.MatchString(s.String()) {
		t.Fatalf("the observer shows a decision it could not make:\n%s", s.Framed())
	}
	obs.Checkpoint("observer-prompt")

	// The owner decides; the observer's pane closes by itself.
	owner.Send(harness.KeyEnter)
	obs.WaitGone(permissionQuestion)
	obs.WaitFlat("Approved-follow-up-marker.")
	f.waitApprovalState(id, "APPROVED")
}
