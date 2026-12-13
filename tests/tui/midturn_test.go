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
		Rules:    []harness.Rule{harness.Allow("Bash")},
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
	// The shell call folds into a collapsed group (REND-24).
	tool, msg, ack := s.Row("Ran 1 shell command"), s.LastRow(promptGlyph+" midturn-queued-msg"), s.Row("Midturn-ack-marker")
	if tool < 0 || msg < tool || ack < msg {
		t.Fatalf("rows: tool %d, queued prompt %d, ack %d:\n%s", tool, msg, ack, s.Framed())
	}
	if strings.Contains(s.String(), "while you were working") {
		t.Fatalf("the model's wrapper is shown:\n%s", s.Framed())
	}
}

// The other half of COMP-31: a prompt queued during a turn that makes no
// tool call (so there is no tool round to take it) is submitted as the
// next turn as soon as the turn ends, without any key; it never stays
// stuck in the queue.
func TestQueuedMessageRunsAfterTextOnlyTurn(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	submit(term, "e2e stream")
	f.d.WaitHeld("stream")
	term.WaitFlat(streamFirstChunk)
	submit(term, "after-text-queued")
	term.WaitFor(func(s harness.Screen) bool {
		r := s.Row("after-text-queued")
		return r >= 0 && s.LastRow(queuedRowMark) == r+1
	})
	f.d.Release("stream")
	term.WaitFlat(streamCompleteMark)
	// The echo fallback answers the queued prompt as its own turn.
	term.WaitFlat("(fake) after-text-queued")
	s := waitIdle(term)
	if s.Contains(" Queued ·") || s.Contains(hintQueued) {
		t.Fatalf("a prompt stayed queued after the turn ended:\n%s", s.Framed())
	}
}

// Claude Code 2.1.336 (docs/cc-parity/midturn-queue.md): a slash command
// that is not immediate and `!` input typed while the turn runs are
// queued, drawn as `❯ /name` and `! command` in the queue view, and run
// once the turn has ended.
func TestQueuedCommandAndShellRunAfterTurn(t *testing.T) {
	f := newFixture(t)
	// 120x40: the whole /context record and the shell command after it
	// stay on the screen, so their order is read from the final screen
	// (at 80x24 the shell output scrolls the record's title away at once).
	term := f.start(normal)
	submit(term, "e2e stream")
	f.d.WaitHeld("stream")
	term.WaitFlat(streamFirstChunk)
	submit(term, "/context")
	submit(term, "!echo queued-bang")
	s := term.WaitFor(func(s harness.Screen) bool {
		return s.Contains(promptGlyph+" /context") && s.Contains("! echo queued-bang") && s.Contains(" Queued ·")
	})
	term.Checkpoint("queued")
	if s.ContainsFlat("Context Usage") {
		t.Fatalf("/context ran mid-turn:\n%s", s.Framed())
	}
	f.d.Release("stream")
	term.WaitFlat(streamCompleteMark)
	term.WaitFor(func(s harness.Screen) bool {
		// " Queued ·", not "Queued": the banner's workspace path holds
		// the test name.
		return s.Contains("⎿  queued-bang") && !s.Contains(" Queued ·")
	})
	s = waitIdle(term)
	if s.Contains(" Queued ·") {
		t.Fatalf("an entry stayed queued:\n%s", s.Framed())
	}
	// /context runs first (its usage is recorded in the transcript, as
	// in Claude Code's fullscreen renderer); the shell command runs next.
	ctx, sh := s.Row("Context usage"), s.Row("! echo queued-bang")
	if ctx < 0 || sh < 0 || ctx > sh || !s.Contains("/context all to expand") {
		t.Fatalf("/context (row %d) did not run before the shell command (row %d):\n%s", ctx, sh, s.Framed())
	}
}

// Esc with two prompts queued (Claude Code 2.1.336): the turn stops and
// both queued prompts start together as ONE next turn: two prompt rows,
// one answer.
func TestEscRunsWaitingPromptsAsOneTurn(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	queueTwo(f, term)
	term.Send(harness.KeyEsc)
	// The cancel lands before the stream is let go: released first, the
	// stream could end on its own (tmux delivers keys more slowly) and
	// the queue would follow a completed turn, not an interrupted one.
	term.WaitFor(turnInterrupted)
	f.d.Release("stream")
	// The fake provider echoes the last user message of the request.
	term.WaitFlat("(fake) queued-beta")
	s := waitIdle(term)
	term.Checkpoint("batched")
	if s.ContainsFlat("(fake) queued-alpha") || s.Count("(fake)") != 1 || !pointerRow(s, "queued-alpha") {
		t.Fatalf("the second queued prompt ran as a turn of its own:\n%s", s.Framed())
	}
	if !pointerRow(s, "queued-beta") || s.Contains(" Queued ·") {
		t.Fatalf("the joined prompt is not shown as sent:\n%s", s.Framed())
	}
}

// Claude Code 2.1.339 (live 2026-12-10): an immediate command run while
// the turn runs opens at once, and its outcome is a transient notice on
// the row above the prompt box ("Cancelled" for /effort dismissed with
// Esc), gone after about 8 s; nothing enters the transcript. A model
// whose effort support is only guessed (the fake model) gets the effort
// slider, not "Effort is fixed on".
func TestImmediateCommandResultIsTransientMidTurn(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)
	submit(term, "e2e stream")
	f.d.WaitHeld("stream")
	term.WaitFlat(streamFirstChunk)
	submit(term, "/effort")
	term.WaitFlat("esc to cancel")
	term.Send(harness.KeyEsc)
	s := term.WaitFor(func(s harness.Screen) bool { return s.Contains("Cancelled") && !s.Contains("esc to cancel") })
	term.Checkpoint("notice")
	if s.Contains("⎿  Cancelled") || s.ContainsFlat("Effort is fixed on") {
		t.Fatalf("the result entered the transcript:\n%s", s.Framed())
	}
	f.d.Release("stream")
	term.WaitFlat(streamCompleteMark)
	s = term.WaitFor(func(s harness.Screen) bool { return !s.Contains("Cancelled") })
	if s.Contains(promptGlyph + " /effort") {
		t.Fatalf("the command entered the transcript:\n%s", s.Framed())
	}
}

// Claude Code 2.1.341 (live 2026-12-10, docs/cc-parity/knowledge/14-tui.md
// "Slash commands typed mid-turn"), one command of each group typed while
// the turn runs:
//   - immediate with a result: /color blue runs at once, its outcome a
//     notice ("Session color set to: blue"), nothing in the transcript;
//   - immediate with a dialog: /help opens over the turn, and Esc leaves
//     "Help dialog dismissed" on the notifications row;
//   - queued: an unknown name and /diff show in the queue view and run
//     after the turn, the unknown one answered then with
//     "Unknown command: /nosuchcmd".
func TestMidTurnCommandGroups(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)
	submit(term, "e2e stream")
	f.d.WaitHeld("stream")
	term.WaitFlat(streamFirstChunk)

	submit(term, "/color blue")
	s := term.WaitFor(func(s harness.Screen) bool { return s.Contains("Session color set to: blue") })
	term.Checkpoint("immediate")
	if s.Contains("⎿  Session color") || s.Contains(promptGlyph+" /color") {
		t.Fatalf("the immediate command entered the transcript:\n%s", s.Framed())
	}

	submit(term, "/help")
	term.WaitFlat("esc to close")
	term.Send(harness.KeyEsc)
	s = term.WaitFor(func(s harness.Screen) bool {
		return s.Contains("Help dialog dismissed") && !s.Contains("esc to close")
	})
	term.Checkpoint("dialog")

	submit(term, "/nosuchcmd")
	submit(term, "/diff")
	s = term.WaitFor(func(s harness.Screen) bool {
		return s.Contains(promptGlyph+" /nosuchcmd") && s.Contains(promptGlyph+" /diff") && s.Contains(" Queued ·")
	})
	term.Checkpoint("queued")
	if s.ContainsFlat("Unknown command") {
		t.Fatalf("the unknown command was answered mid-turn:\n%s", s.Framed())
	}
	f.d.Release("stream")
	term.WaitFlat(streamCompleteMark)
	s = term.WaitFor(func(s harness.Screen) bool { return s.ContainsFlat("Unknown command: /nosuchcmd") })
	term.Checkpoint("after")
	if end, unk := s.Row(streamCompleteMark), s.Row("Unknown command: /nosuchcmd"); end < 0 || unk < end {
		t.Fatalf("the unknown command (row %d) was not answered after the turn (row %d):\n%s", unk, end, s.Framed())
	}
}
