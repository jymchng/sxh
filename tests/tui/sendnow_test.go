package tui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const sendnowScript = "testdata/scripts/sendnow.json"

// COMP-30 (composer-keys.md §9.7): Ctrl+X Ctrl+S while a long shell runs
// sends the queued message at once. Like Claude Code, the turn is not
// cancelled: the shell moves to the background without stopping, the
// tool round ends, and the model reads the message inside the same turn.
// The shell waits 90 s, so the ack marker can only come from send now;
// it does not sleep, since a message moves a sleeping command to the
// background at once (Claude Code 2.1.349, D349-45/46);
// without it the turn would wait for the shell.
func TestSendNowMovesRunningShell(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(sendnowScript),
		Rules:    []harness.Rule{harness.Allow("Bash")},
	})
	term := f.start(classic)
	submit(term, "e2e sendnow")
	term.WaitFlat("tail -f /dev/null")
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
	// COMP-41: the moved shell stays in its group, as in Claude Code
	// 2.1.341 (`Ran 1 shell command`), and keeps running.
	if !s.ContainsFlat("1 shell command") || s.ContainsFlat("Moved to the background") || !s.ContainsFlat("1 shell") {
		t.Fatalf("the moved shell is not in its group:\n%s", s.Framed())
	}
	tool, msg, ack := s.Row("1 shell command"), s.LastRow(promptGlyph+" sendnow-queued-msg"), s.Row("Sendnow-ack-marker")
	if tool < 0 || msg < tool || ack < msg {
		t.Fatalf("rows: tool %d, queued prompt %d, ack %d:\n%s", tool, msg, ack, s.Framed())
	}
}

// COMP-41 (Claude Code 2.1.341, live): Ctrl+X Ctrl+S with /context in
// the composer while a long shell runs. The command is queued, the shell
// moves to the background, and the turn ends at that tool round without
// asking the model again; /context then runs at once.
func TestSendNowQueuedCommandEndsTurn(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(sendnowScript),
		Rules:    []harness.Rule{harness.Allow("Bash")},
	})
	term := f.start(classic)
	submit(term, "e2e cmdnow")
	term.WaitFlat("tail -f /dev/null")
	term.Type("/context")
	start := time.Now()
	term.Send(harness.Ctrl('x'))
	term.Send(harness.Ctrl('s'))
	s := term.WaitFlat("Context usage")
	t.Logf("/context ran %v after ctrl+x ctrl+s", time.Since(start))
	term.Checkpoint("command-ran")
	if s.ContainsFlat("Cmdnow-model-asked-again-marker") {
		t.Fatalf("the model was asked again before the command ran:\n%s", s.Framed())
	}
	if s.ContainsFlat("What should") {
		t.Fatalf("an Interrupted row with its question:\n%s", s.Framed())
	}
}

// COMP-41: a custom command sent now is delivered into the running turn,
// as the command line, and the model answers it in the same turn.
func TestSendNowCustomCommandDelivered(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(sendnowScript),
		Rules:    []harness.Rule{harness.Allow("Bash")},
	})
	dir := filepath.Join(f.d.Dir, "home", ".sxh", "commands")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sayhi.md"), []byte("---\ndescription: Say hi\n---\nSay hi to $ARGUMENTS.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	term := f.start(classic)
	submit(term, "e2e cmdnow")
	term.WaitFlat("tail -f /dev/null")
	submit(term, "/sayhi there")
	term.WaitFor(func(s harness.Screen) bool { return s.LastRow(queuedRowMark) >= 0 })
	term.Send(harness.Ctrl('x'))
	term.Send(harness.Ctrl('s'))
	s := term.WaitFlat("Sayhi-ack-marker: the command arrived in the turn.")
	s = waitIdle(term)
	term.Checkpoint("delivered")
	if s.ContainsFlat("Cmdnow-model-asked-again-marker") || s.ContainsFlat("while you were working") {
		t.Fatalf("not delivered as a command:\n%s", s.Framed())
	}
	tool, line, ack := s.Row("1 shell command"), s.LastRow(promptGlyph+" /sayhi there"), s.Row("Sayhi-ack-marker")
	if tool < 0 || line < tool || ack < line {
		t.Fatalf("rows: tool %d, command %d, ack %d:\n%s", tool, line, ack, s.Framed())
	}
}
