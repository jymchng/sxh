package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// hubfollow (owner rule "follow what Claude Code does", 2026-12-18):
// what Claude Code 2.1.351's agents view does when a session's process
// goes away or the user stops it, side by side with sxh
// (docs/cc-parity/captures/cc-2.1.351/hubfollow).

// openHubAndDispatch opens /hub from a fresh session and dispatches text.
func openHubAndDispatch(t *testing.T, term *harness.Term, text string) {
	t.Helper()
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	term.Type(text)
	term.WaitFor(text)
	term.Send(harness.KeyEnter)
}

// HUB-03: a turn sxh-daemon lost in a crash is respawned as Claude Code
// respawns a background worker that exited unexpectedly: the row reads
// `exit -1; respawning` under Working for the respawn delay, then the
// turn goes on and finishes.
func TestHubRespawnsACrashedTurnLikeClaudeCode(t *testing.T) {
	f := newFixture(t, harness.DaemonOptions{
		Rules: []harness.Rule{harness.Ask("Bash")},
		Env:   []string{"SXH_RESPAWN_DELAY=6s"},
	})
	term := f.start(classic)
	openHubAndDispatch(t, term, "e2e stream hubfollow respawn")
	f.d.WaitHeld("stream")
	term.Checkpoint("hubfollow-before-crash")

	f.d.Kill()
	f.d.Start()
	s := term.WaitFor(harness.All("exit -1; respawning", "  Working"), 30*time.Second)
	if !rowBetween(s, "exit -1; respawning", "  Working", "  Completed") {
		t.Fatalf("the crashed turn is not under Working:\n%s", s.Framed())
	}
	if row := rowWith(s, "exit -1; respawning"); !strings.Contains(row, "✻ ") {
		t.Fatalf("a respawning row holds a steady ✻: %q\n%s", row, s.Framed())
	}
	term.Checkpoint("hubfollow-respawning")

	// The respawn: the turn runs again (its prompt had no answer yet, so
	// it is run again, as Claude Code resubmits it) and finishes.
	term.WaitGone("exit -1; respawning", 30*time.Second)
	f.d.Release("stream")
	s = term.WaitFor(harness.All("1 completed", "First-chunk-visible."), 30*time.Second)
	if !rowBetween(s, "First-chunk-visible.", "  Completed", hubPlaceholder) {
		t.Fatalf("the respawned turn did not finish under Completed:\n%s", s.Framed())
	}
	term.Checkpoint("hubfollow-respawned")
}

// HUB-03: a turn sxh-daemon stopped (not a planned restart) reads
// `stopped` under Completed, as Claude Code's `claude daemon stop` stops
// its background sessions (sxh read `interrupted`).
func TestHubDaemonStopReadsStoppedLikeClaudeCode(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	openHubAndDispatch(t, term, "e2e stream hubfollow stop")
	f.d.WaitHeld("stream")

	f.d.Stop()
	f.d.Start()
	s := term.WaitFor(harness.All("1 completed", "  Completed"), 30*time.Second)
	row := rowWith(s, "e2e stream hubfollow")
	if !strings.Contains(row, "∙ ") || !strings.Contains(row, "stopped") || strings.Contains(s.String(), "interrupted") {
		t.Fatalf("the stopped session's row %q:\n%s", row, s.Framed())
	}
	term.Checkpoint("hubfollow-daemon-stopped")
}

// HUB-03: Ctrl+X on a session whose background agents run stops them
// too, as Claude Code's stop ends the session's worker: the row reads
// `stopped` under Completed (not Working) and the agents' turns end.
func TestHubStopEndsBackgroundAgentsLikeClaudeCode(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	openHubAndDispatch(t, term, "e2e default agents hubfollow")
	f.d.WaitHeld("default-agents")
	s := term.WaitFor(harness.All("1 working", "e2e default agents"), 30*time.Second)
	if !rowBetween(s, "e2e default agents", "  Working", "  Completed") {
		t.Fatalf("the session with running agents is not under Working:\n%s", s.Framed())
	}
	term.Checkpoint("hubfollow-agents-working")

	term.Send(harness.KeyCtrlX)
	term.WaitFor("stopped · ctrl+x again to remove")
	s = term.WaitFor(harness.All("1 completed", "  Completed", "stopped"), 30*time.Second)
	if s.Contains("1 working") {
		t.Fatalf("the stopped session still works:\n%s", s.Framed())
	}
	term.Checkpoint("hubfollow-agents-stopped")
	eventually(t, "the background agents' turns end", func() bool {
		for _, sess := range f.sessions() {
			for _, st := range f.turnStatuses(sess["id"].(string)) {
				if st == "RUNNING" || st == "PENDING" || st == "WAITING_FOR_APPROVAL" {
					return false
				}
			}
		}
		return true
	})
}
