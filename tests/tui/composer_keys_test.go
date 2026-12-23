package tui

import (
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Composer Up/Down, with and without queued messages (COMP-05, COMP-28,
// COMP-29, COMP-36, KEY-08; docs/cc-parity/research/composer-keys.md).
// A held turn ("e2e stream" parks on the "stream" gate) keeps the
// prompts typed after it queued.

const (
	hintQueued          = "Press up to edit queued messages"
	hintQueuedSelect    = "Press up to select a queued message, then Enter to edit it" // gone in Claude Code 2.1.337
	envQueueSelectFlow  = "SXH_KB_COHESION_FIXES=1"
	queuedRowMark       = "Queued"
	takingBackMark      = "Taking your message back"
	footerTasksFocused  = "enter to view tasks"
	footerTasksUnfocus  = "↓ to manage"
	tasksDialogHint     = "esc to close"
	backgroundDoneMark  = "Background-started-marker."
	streamFirstChunk    = "First-chunk-visible."
	streamCompleteMark  = "Stream-complete-marker."
	helloAnswerFragment = "scripted fake provider."
)

// queueTwo starts a held turn and queues two prompts behind it.
func queueTwo(f *fixture, term *harness.Term) {
	submit(term, "e2e stream")
	f.d.WaitHeld("stream")
	term.WaitFlat(streamFirstChunk)
	for _, p := range []string{"queued-alpha", "queued-beta"} {
		submit(term, p)
		// Queued in the daemon, not only sent: the prompt is the row
		// right above the "Queued" line (a prompt still on its way is
		// drawn above the queue, a blank row apart).
		term.WaitFor(func(s harness.Screen) bool { r := s.Row(p); return r >= 0 && s.Row(queuedRowMark) == r+1 })
	}
}

// pointerRow reports a queue row that carries the prompt pointer.
func pointerRow(s harness.Screen, text string) bool {
	return s.Contains(promptGlyph + " " + text)
}

// Default flow (Claude Code's default): Up takes every queued prompt
// back into the composer as one draft; Enter queues the draft again.
func TestComposerQueueTakeAllBack(t *testing.T) {
	f := newFixture(t)
	// Claude Code 2.1.337 has no selection flow: the variable that
	// turned it on in 2.1.335 changes nothing.
	f.env = []string{envQueueSelectFlow}
	term := f.start(classic)
	queueTwo(f, term)
	s := term.WaitFor(hintQueued)
	if s.Contains(hintQueuedSelect) {
		t.Fatalf("the selection hint shows with %s:\n%s", envQueueSelectFlow, s.Framed())
	}
	term.Checkpoint("queued")

	term.Send(harness.KeyUp)
	term.WaitGone(queuedRowMark)
	s = term.WaitGone(takingBackMark) // the daemon is handing the prompts back
	a, b := s.LastRow("queued-alpha"), s.LastRow("queued-beta")
	if a < 0 || b != a+1 || s.Count("queued-alpha") != 1 {
		t.Fatalf("want the two prompts back in the composer on consecutive rows (rows %d, %d):\n%s", a, b, s.Framed())
	}
	// With a draft in the composer the footer shows no key hint, the
	// interrupt hint included (Claude Code 2.1.337, COMP-39): the
	// daemon says whether the turn still runs.
	if s.Contains(hintInterrupt) {
		t.Fatalf("the interrupt hint shows behind a draft:\n%s", s.Framed())
	}
	if !f.turnActive(f.sessionID()) {
		t.Fatalf("taking prompts back must not interrupt the turn (turns %v):\n%s", f.turnStatuses(f.sessionID()), s.Framed())
	}
	term.Checkpoint("taken-back")

	// The draft goes out as one prompt once the held turn is done.
	f.d.Release("stream")
	term.WaitFlat(streamCompleteMark)
	f.waitTurnsSettled(f.sessionID())
	term.Send(harness.KeyEnter)
	term.WaitFlat("(fake) queued-alpha")
	waitIdle(term)
}

// No queue: Up and Down move inside a multi-line draft first, then walk
// history (`History N/M` in the rule), and walking back down restores the
// draft.
func TestComposerHistoryWalkAndDraftRestore(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	submit(term, "e2e hello")
	term.WaitFlat(helloAnswerFragment)
	waitIdle(term)

	term.Type("draft-one")
	term.Send(harness.KeyCtrlJ)
	term.Type("draft-two")
	term.WaitFor("draft-two")

	// Up on the second line moves the caret; the draft stays.
	term.Send(harness.KeyUp)
	term.Type("X")
	s := term.WaitFor("draft-oneX")
	if !s.Contains("draft-two") || s.Contains("History ") {
		t.Fatalf("Up inside a multi-line draft left the draft:\n%s", s.Framed())
	}
	// Up on the first line walks history.
	term.Send(harness.KeyUp)
	s = term.WaitFor("History 1/1")
	if s.Contains("draft-oneX") || s.Count("e2e hello") != 2 {
		t.Fatalf("want the history entry in place of the draft:\n%s", s.Framed())
	}
	term.Checkpoint("history")
	// Down restores the draft exactly.
	term.Send(harness.KeyDown)
	s = term.WaitGone("History ")
	a, b := s.Row("draft-oneX"), s.Row("draft-two")
	if a < 0 || b != a+1 || s.Count("e2e hello") != 1 {
		t.Fatalf("draft not restored (rows %d, %d):\n%s", a, b, s.Framed())
	}
	// The caret is at the start of the restored draft: Down walks its
	// lines before anything else.
	term.Type("Y")
	term.WaitFor("Ydraft-oneX")
}

// COMP-05, the owner's report: Up walked history only as far as a
// recalled "/effort", whose "/" menu then took the arrows. Claude Code
// suppresses completions while an unedited history entry is shown
// (useTypeahead suppressSuggestions), so Up walks past slash commands,
// commands with arguments and "!" commands to the oldest prompt, and Down
// walks back to the draft.
func TestComposerHistoryWalksPastSlashCommands(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	submit(term, "e2e hello")
	term.WaitFlat(helloAnswerFragment)
	waitIdle(term)
	submit(term, "/effort")
	term.WaitFlat("esc to cancel")
	term.Send(harness.KeyEsc)
	term.WaitFor(func(s harness.Screen) bool { return !s.Contains("esc to cancel") })
	submit(term, "/color blue")
	term.WaitFlat("Session color set to: blue")
	submit(term, "!echo HIST-mark")
	term.WaitFlat("⎿HIST-mark")
	waitIdle(term)

	term.Type("my-draft")
	term.WaitFor("my-draft")
	const effortDesc = "Set the model's effort level"
	steps := []struct{ title, text string }{
		{"History 4/4", "echo HIST-mark"},
		{"History 3/4", "/color blue"},
		{"History 2/4", "/effort"},
		{"History 1/4", "e2e hello"},
	}
	for _, st := range steps {
		term.Send(harness.KeyUp)
		s := term.WaitFor(st.title)
		if s.Contains("my-draft") || s.Contains(effortDesc) {
			t.Fatalf("%s: want %q recalled with no menu:\n%s", st.title, st.text, s.Framed())
		}
		term.Checkpoint(st.title)
	}
	for i := len(steps) - 2; i >= 0; i-- {
		term.Send(harness.KeyDown)
		if s := term.WaitFor(steps[i].title); s.Contains(effortDesc) {
			t.Fatalf("%s: a menu opened walking down:\n%s", steps[i].title, s.Framed())
		}
	}
	term.Send(harness.KeyDown)
	s := term.WaitGone("History ")
	if !s.Contains("my-draft") || s.Contains(effortDesc) {
		t.Fatalf("draft not restored:\n%s", s.Framed())
	}
}

// Down on the last row focuses the footer pill of a background shell,
// also with text in the composer (Claude Code 2.1.339 then shows no key
// hint: the focus is the reversed pill, and Enter opens the tasks);
// Esc returns to the composer. Ctrl+N goes where Down goes.
func TestComposerDownToFooterPill(t *testing.T) {
	f := newFixture(t, harness.DaemonOptions{Rules: []harness.Rule{harness.Allow("Bash")}})
	term := f.start(classic)
	submit(term, "e2e background")
	term.WaitFlat(backgroundDoneMark)
	waitIdle(term)
	term.WaitFor(footerTasksUnfocus)

	term.Type("keep-this-draft")
	term.WaitFor("keep-this-draft")
	term.WaitGone("shell · " + footerTasksUnfocus) // no hint with a draft
	for _, k := range []harness.Key{harness.KeyDown, harness.Ctrl('n')} {
		term.Send(k)
		term.Send(harness.KeyEnter) // on the focused pill: the tasks dialog
		term.WaitFor(tasksDialogHint)
		term.Checkpoint("footer-focused")
		term.Send(harness.KeyEsc)
		s := term.WaitGone(tasksDialogHint)
		if !s.Contains("keep-this-draft") {
			t.Fatalf("Esc from the tasks lost the draft:\n%s", s.Framed())
		}
	}
}
