package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const midturnScript = "testdata/scripts/midturn.json"

// COMP-31 (composer-keys.md §9): a message queued while the turn runs a
// tool reaches the model at the next tool round, inside the same turn,
// not after it. The fake provider answers the second model call with the
// ack marker only when the last user message is the queued message in
// its mid-turn wrapper; otherwise the turn would print the
// not-delivered marker and the queued prompt would be echoed as a turn
// of its own.
func TestQueuedMessageDeliveredAtToolRound(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(midturnScript),
		Rules:    []harness.Rule{harness.Allow("execute_shell")},
	})
	term := f.start(classic)
	submit(term, "e2e midturn")
	f.d.WaitHeld("midturn")
	term.WaitFlat("Midturn-working.")

	submit(term, "midturn-queued-msg")
	term.WaitFor(func(s harness.Screen) bool {
		r := s.Row("midturn-queued-msg")
		return r >= 0 && s.LastRow(queuedRowMark) == r+1 // the test name in the header path holds "Queued"
	})
	term.Checkpoint("queued")

	f.d.Release("midturn")
	s := term.WaitFlat("Midturn-ack-marker: read at the tool round.")
	s = waitIdle(term)
	term.Checkpoint("delivered")
	if s.Contains(" Queued ·") {
		t.Fatalf("the Queued row stayed after delivery:\n%s", s.Framed())
	}
	if s.ContainsFlat("Midturn-not-delivered-marker") || s.ContainsFlat("(fake) midturn-queued-msg") {
		t.Fatalf("the queued message was not delivered at the tool round:\n%s", s.Framed())
	}
	// The prompt shows where it was taken: after the tool, before the
	// answer to it.
	tool, msg, ack := s.Row("midturn-tool-ok"), s.LastRow(promptGlyph+" midturn-queued-msg"), s.Row("Midturn-ack-marker")
	if tool < 0 || msg < tool || ack < msg {
		t.Fatalf("rows: tool %d, queued prompt %d, ack %d:\n%s", tool, msg, ack, s.Framed())
	}
	if strings.Contains(s.String(), "while you were working") {
		t.Fatalf("the model's wrapper is shown:\n%s", s.Framed())
	}
}
