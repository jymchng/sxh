package tui

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const sendnowScript = "testdata/scripts/sendnow.json"

// COMP-30 (composer-keys.md §9.7): Ctrl+X Ctrl+S while a long shell runs
// sends the queued message at once. Like Claude Code, the turn is not
// cancelled: the shell moves to the background without stopping, the
// tool round ends, and the model reads the message inside the same turn.
// The shell sleeps 90 s, so the ack marker can only come from send now;
// without it the turn would wait for the shell.
func TestSendNowMovesRunningShell(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(sendnowScript),
		Rules:    []harness.Rule{harness.Allow("execute_shell")},
	})
	term := f.start(classic)
	submit(term, "e2e sendnow")
	term.WaitFlat("sleep 90")
	submit(term, "sendnow-queued-msg")
	term.WaitFor(func(s harness.Screen) bool {
		r := s.Row("sendnow-queued-msg")
		return r >= 0 && s.LastRow(queuedRowMark) == r+1
	})
	term.Checkpoint("queued")

	start := time.Now()
	term.Send(harness.Ctrl('x'))
	term.Send(harness.Ctrl('s'))
	s := term.WaitFlat("Sendnow-ack-marker: read while the shell ran.")
	t.Logf("delivered %v after ctrl+x ctrl+s", time.Since(start))
	s = waitIdle(term)
	term.Checkpoint("sent-now")
	if s.Contains(" Queued ·") || s.ContainsFlat("Sendnow-not-delivered-marker") || s.ContainsFlat("(fake) sendnow-queued-msg") {
		t.Fatalf("the queued message was not sent into the running turn:\n%s", s.Framed())
	}
	if !s.ContainsFlat("Moved to the background") {
		t.Fatalf("the shell did not move to the background:\n%s", s.Framed())
	}
	tool, msg, ack := s.Row("sleep 90"), s.LastRow(promptGlyph+" sendnow-queued-msg"), s.Row("Sendnow-ack-marker")
	if tool < 0 || msg < tool || ack < msg {
		t.Fatalf("rows: tool %d, queued prompt %d, ack %d:\n%s", tool, msg, ack, s.Framed())
	}
}
