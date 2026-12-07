package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Composer Up/Down, with and without queued messages (COMP-05, COMP-28,
// COMP-29, COMP-36, KEY-08; docs/cc-parity/research/composer-keys.md).
// A held turn ("e2e stream" parks on the "stream" gate) keeps the
// prompts typed after it queued.

const (
	hintQueued          = "Press up to edit queued messages"
	hintQueuedSelect    = "Press up to select a queued message, then Enter to edit it"
	hintSelectedOlder   = "Press Enter to edit the selected message, or up again for an older one"
	hintSelectedOldest  = "Press Enter to edit the selected message, or up again for history"
	envQueueSelectFlow  = "SXH_KB_COHESION_FIXES=1"
	queuedRowMark       = "Queued"
	footerTasksFocused  = "enter to view tasks"
	footerTasksUnfocus  = "↓ to manage"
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
	term := f.start(classic)
	queueTwo(f, term)
	s := term.WaitFor(hintQueued)
	if s.Contains(hintQueuedSelect) {
		t.Fatalf("the selection hint shows without %s:\n%s", envQueueSelectFlow, s.Framed())
	}
	term.Checkpoint("queued")

	term.Send(harness.KeyUp)
	s = term.WaitGone(queuedRowMark)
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

// Selection flow (SXH_KB_COHESION_FIXES=1): Up selects the newest queued
// prompt, Up again the older one, Up again goes to history; Esc leaves
// the selection; Enter takes the selected prompt back for editing.
func TestComposerQueueSelectAndEdit(t *testing.T) {
	f := newFixture(t)
	f.env = []string{envQueueSelectFlow}
	term := f.start(classic)
	queueTwo(f, term)
	s := term.WaitFor(hintQueuedSelect)
	// Claude Code 2.1.336: every queued prompt has its pointer while
	// nothing is selected.
	if !pointerRow(s, "queued-alpha") || !pointerRow(s, "queued-beta") {
		t.Fatalf("queue view without a selection:\n%s", s.Framed())
	}

	// Up: the newest; Up: the older one.
	term.Send(harness.KeyUp)
	s = term.WaitFor(hintSelectedOlder)
	if !pointerRow(s, "queued-beta") || pointerRow(s, "queued-alpha") {
		t.Fatalf("the newest queued prompt is not the selected row:\n%s", s.Framed())
	}
	term.Checkpoint("selected-newest")
	term.Send(harness.KeyUp)
	s = term.WaitFor(hintSelectedOldest)
	if !pointerRow(s, "queued-alpha") || pointerRow(s, "queued-beta") {
		t.Fatalf("the older queued prompt is not the selected row:\n%s", s.Framed())
	}
	term.Checkpoint("selected-oldest")

	// Esc leaves the selection and does not interrupt the turn.
	term.Send(harness.KeyEsc)
	s = term.WaitFor(hintQueuedSelect)
	if !s.Contains(hintInterrupt) || !s.Contains(queuedRowMark) {
		t.Fatalf("Esc in selection mode did more than leave it:\n%s", s.Framed())
	}

	// Up, Up, Up: past the oldest prompt into history (the newest entry
	// is the prompt queued last). Both prompts stay queued.
	term.Send(harness.KeyUp)
	term.WaitFor(hintSelectedOlder)
	term.Send(harness.KeyUp)
	term.WaitFor(hintSelectedOldest)
	term.Send(harness.KeyUp)
	s = term.WaitFor("History 3/3")
	if s.Count("queued-beta") != 2 || !s.Contains(queuedRowMark) {
		t.Fatalf("want the newest history entry in the composer and both prompts still queued:\n%s", s.Framed())
	}
	term.Checkpoint("history")
	term.Send(harness.KeyDown)
	term.WaitFor(hintQueuedSelect)

	// Up, Up, Enter: the older prompt comes back for editing; the newer
	// one stays queued.
	term.Send(harness.KeyUp)
	term.WaitFor(hintSelectedOlder)
	term.Send(harness.KeyUp)
	term.WaitFor(hintSelectedOldest)
	term.Send(harness.KeyEnter)
	s = term.WaitFor(func(s harness.Screen) bool {
		return s.Count("queued-alpha") == 1 && s.Contains(queuedRowMark) && !strings.Contains(s.String(), hintSelectedOldest)
	})
	if s.LastRow("queued-alpha") < s.LastRow(queuedRowMark) || s.Row("queued-beta") > s.LastRow(queuedRowMark) {
		t.Fatalf("want queued-alpha in the composer and queued-beta still queued:\n%s", s.Framed())
	}
	term.Type("-edited")
	term.WaitFor("queued-alpha-edited")
	term.Checkpoint("editing")

	// The turn ends, the queued prompt runs, then the edited one is sent.
	f.d.Release("stream")
	term.WaitFlat(streamCompleteMark)
	term.WaitFlat("(fake) queued-beta")
	f.waitTurnsSettled(f.sessionID()) // no interrupt hint behind the draft
	term.Send(harness.KeyEnter)
	term.WaitFlat("(fake) queued-alpha-edited")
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

// Down on the last row focuses the footer pill of a background shell,
// also with text in the composer; Esc returns to the composer.
func TestComposerDownToFooterPill(t *testing.T) {
	f := newFixture(t, harness.DaemonOptions{Rules: []harness.Rule{harness.Allow("execute_shell")}})
	term := f.start(classic)
	submit(term, "e2e background")
	term.WaitFlat(backgroundDoneMark)
	waitIdle(term)
	term.WaitFor(footerTasksUnfocus)

	term.Type("keep-this-draft")
	term.WaitFor("keep-this-draft")
	term.Send(harness.KeyDown)
	s := term.WaitFor(footerTasksFocused)
	if !s.Contains("keep-this-draft") {
		t.Fatalf("focusing the footer lost the draft:\n%s", s.Framed())
	}
	term.Checkpoint("footer-focused")
	term.Send(harness.KeyEsc)
	s = term.WaitGone(footerTasksFocused)
	if !s.Contains("keep-this-draft") {
		t.Fatalf("Esc from the footer lost the draft:\n%s", s.Framed())
	}
}
