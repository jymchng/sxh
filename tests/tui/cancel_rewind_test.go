package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// COMP-32 (Claude Code's auto_restore_cancel; docs/protocol/turns.md §9):
// Esc on a turn that has produced nothing puts its prompt back into the
// composer and takes it out of the conversation: the transcript has no
// user row for it, the daemon records session.rewound
// {reason: "cancelled_before_output"}, and the next request to the model
// does not carry the cancelled prompt (rule after-stall of the scenario
// script fails the turn if it does).
func TestEscBeforeOutputRestoresPrompt(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		id := f.sessionID()
		const prompt, marker = "e2e stall cancelled-prompt-marker", "cancelled-prompt-marker"

		submit(term, prompt)
		f.d.WaitHeld("stall")
		term.WaitFor(hintInterrupt)
		// The prompt is a user row now, and the composer is empty.
		s := term.WaitFor(harness.All(marker, hintInterrupt))
		if row, last := s.Row(marker), s.LastRow(promptGlyph); row < 0 || row >= last {
			t.Fatalf("the running prompt (row %d) must be a transcript row above the composer (row %d):\n%s", row, last, s.Framed())
		}
		term.Checkpoint("stalled")

		term.Send(harness.KeyEsc)
		// The prompt is back in the composer, once, and nowhere else. (A
		// composer with text hides "? for shortcuts", so the idle state
		// is the missing interrupt hint.)
		s = term.WaitFor(func(s harness.Screen) bool {
			return !s.Contains(hintInterrupt) && s.Count(marker) == 1 &&
				s.Row(marker) == s.LastRow(promptGlyph) && s.Row(promptGlyph) == s.LastRow(promptGlyph)
		})
		term.Checkpoint("restored")
		if s.ContainsFlat("never-shown-stall-marker") {
			t.Fatalf("the cancelled turn's text was rendered:\n%s", s.Framed())
		}
		// The daemon cancelled the turn and rewound it.
		eventually(t, "the turn to be cancelled in the daemon", func() bool {
			st := f.turnStatuses(id)
			return len(st) == 1 && (st[0] == "CANCELLED" || st[0] == "INTERRUPTED")
		})
		eventually(t, "session.rewound cancelled_before_output", func() bool {
			return strings.Contains(f.eventsJSON(id, "session.rewound"), `"reason":"cancelled_before_output"`)
		})
		if h := f.historyJSON(id); strings.Contains(h, marker) {
			t.Fatalf("the cancelled prompt is still in the conversation:\n%s", h)
		}
		f.d.Release("stall")

		// The restored prompt is editable text: clear it, then send
		// another prompt. Its request must not carry the cancelled one.
		term.Send(harness.Ctrl('u'))
		term.WaitFor(func(s harness.Screen) bool { return s.Count(marker) == 0 })
		submit(term, "e2e after-stall")
		term.WaitFlat("After-stall-clean-marker.")
		s = waitIdle(term)
		if s.ContainsFlat("never-shown-stall-marker") || s.ContainsFlat("expectation failed") || s.Count(marker) != 0 {
			t.Fatalf("the cancelled prompt came back:\n%s", s.Framed())
		}
	})
}

// The counter-case: once the turn has produced output, Esc keeps the
// prompt where it is. The composer stays empty, the user row stays in
// the transcript, nothing is rewound, and the next request carries the
// prompt (rule after-interrupt fails the turn if it does not). As in
// Claude Code 2.1.351 (captures cc-2.1.351/r3-tui 09/12), the reply so far
// stays on screen and in the conversation, followed by "[Request
// interrupted by user]" (rule after-interrupt checks both).
func TestEscAfterOutputKeepsPrompt(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		id := f.sessionID()
		const prompt, marker = "e2e interrupt kept-prompt-marker", "kept-prompt-marker"

		submit(term, prompt)
		f.d.WaitHeld("interrupt")
		term.WaitFlat("Interrupt-first-chunk.")
		term.WaitFor(hintInterrupt)
		term.Send(harness.KeyEsc)
		term.WaitFor(turnInterrupted)
		s := waitIdle(term)
		term.Checkpoint("kept")
		if !s.ContainsFlat("Interrupt-first-chunk.") {
			t.Fatalf("the reply so far left the screen:\n%s", s.Framed())
		}
		if n := s.Count(marker); n != 1 || s.Row(marker) >= s.LastRow(promptGlyph) {
			t.Fatalf("the prompt must stay a transcript row and not return to the composer (%d on screen, row %d, composer row %d):\n%s",
				n, s.Row(marker), s.LastRow(promptGlyph), s.Framed())
		}
		eventually(t, "the turn to be cancelled in the daemon", func() bool {
			st := f.turnStatuses(id)
			return len(st) == 1 && (st[0] == "CANCELLED" || st[0] == "INTERRUPTED")
		})
		if ev := f.eventsJSON(id, "session.rewound"); strings.Contains(ev, "cancelled_before_output") {
			t.Fatalf("a turn with output was rewound: %s", ev)
		}
		if h := f.historyJSON(id); !strings.Contains(h, marker) {
			t.Fatalf("the prompt left the conversation:\n%s", h)
		}
		f.d.Release("interrupt")

		submit(term, "e2e after-interrupt")
		term.WaitFlat("After-interrupt-kept-marker.")
		s = waitIdle(term)
		if s.ContainsFlat("expectation failed") || s.ContainsFlat("never-shown-marker") {
			t.Fatalf("the next request lost the interrupted prompt:\n%s", s.Framed())
		}
	})
}

// eventsJSON is the session's durable events of the given types, as
// JSON text.
func (f *fixture) eventsJSON(sessionID string, types ...string) string {
	f.t.Helper()
	b, err := json.Marshal(f.do("events.replay", map[string]any{"session_id": sessionID, "after": 0, "limit": 1000, "types": types}))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

// historyJSON is the session's conversation as the daemon gives it
// (conversation.history), as JSON text.
func (f *fixture) historyJSON(sessionID string) string {
	f.t.Helper()
	b, err := json.Marshal(f.do("conversation.history", map[string]any{"session_id": sessionID}))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}
