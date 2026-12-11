package tui

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Owner report (2026-12-03): hub notices never went away. Like Claude
// Code's notifications (8 s, HRo), "Too short. Describe the task"
// leaves by itself, and the key hints come back. (Ctrl+X on the session
// the view came from removes it since Claude Code 2.1.341 parity, so it
// no longer gives a refusal to wait for.)
func TestHubNoticeLeaves(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	term.WaitFor("❯ ✻ current session") // the overview has selected the session the hub came from
	const refusal = "Too short. Describe the task"
	term.Type("abc")
	term.WaitFor("❯ abc")
	term.Send(harness.KeyEnter)
	term.WaitFor(refusal)
	shown := time.Now()
	term.Checkpoint("hub-notice")
	term.WaitGone(refusal, 12*time.Second)
	if d := time.Since(shown); d < 6*time.Second {
		t.Fatalf("the notice left after %v, before Claude Code's 8 s", d)
	}
	term.WaitFor("enter to create")
}
