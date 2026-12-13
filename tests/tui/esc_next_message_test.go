package tui

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const escnextScript = "testdata/scripts/escnext.json"

// D346-04 (Claude Code 2.1.346: "after Esc on /compact, a ! command, or
// /rewind to a command, the next message is no longer ignored"): in each
// of the three cases the prompt sent next gets its answer.
func TestNextMessageAnsweredAfterEsc(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(escnextScript),
		Rules:    []harness.Rule{harness.Allow("Bash")},
	})
	term := f.start(classic)
	id := f.sessionID()

	// Esc on a running "!" command: the command comes back in the
	// composer in shell mode; cleared, the next prompt is answered.
	submit(term, "!sleep 30; echo SLEPT")
	term.WaitFlat("Running")
	term.WaitFlat(hintInterrupt)
	term.Send(harness.KeyEsc)
	term.WaitFor(func(s harness.Screen) bool {
		return !s.Contains("Running") && s.Contains("! for shell mode") && s.Contains("sleep 30; echo SLEPT")
	})
	term.Send(harness.Ctrl('u'))
	term.Send(harness.KeyBackspace)
	term.WaitFor(func(s harness.Screen) bool { return !s.Contains("! for shell mode") && !s.Contains("sleep 30") })
	submit(term, "e2e escnext after shell")
	term.WaitFlat("Escnext-answered-after-shell.")
	waitIdle(term)
	term.Checkpoint("after-shell")

	// Esc on /compact while the summary is being written: as in Claude
	// Code 2.1.346 (live), nothing of it stays in the transcript and the
	// command is back in the composer.
	submit(term, "/compact")
	f.d.WaitHeld("escnext-compact")
	term.WaitFor(hintInterrupt)
	term.Send(harness.KeyEsc)
	term.WaitFor(harness.Not(hintInterrupt))
	f.waitTurnsSettled(id)
	s := term.WaitFor(func(s harness.Screen) bool { return s.Contains("❯ /compact") })
	if s.ContainsFlat("Request was aborted") {
		t.Fatalf("the stopped /compact left a row:\n%s", s.Framed())
	}
	term.Send(harness.Ctrl('u'))
	term.WaitFor(func(s harness.Screen) bool { return !s.Contains("❯ /compact") })
	submit(term, "e2e escnext after compact")
	s = term.WaitFlat("Escnext-answered-after-compact.")
	f.d.Release("escnext-compact")
	if s.ContainsFlat("escnext-never-shown-summary") {
		t.Fatalf("the stopped compaction's summary was used:\n%s", s.Framed())
	}
	waitIdle(term)
	term.Checkpoint("after-compact")

	// A rewind to a "!" command: the conversation goes back to before
	// the command's turn, and the next prompt is answered.
	before := len(f.turnStatuses(id))
	submit(term, "!echo Escnext-rewound-away")
	term.WaitFlat("Escnext-shell-read.")
	waitIdle(term)
	turns := list(f.do("turn.list", map[string]any{"session_id": id})["turns"])
	if len(turns) <= before {
		t.Fatalf("the ! command made no turn: %d turns before, %d after", before, len(turns))
	}
	to, _ := turns[before]["id"].(string)
	// session.rewind needs a client attached as controller.
	c := f.d.Dial("e2e-escnext-rewind")
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	if _, err := c.SessionAttach(ctx, id, "controller"); err != nil {
		t.Fatalf("session.attach: %v", err)
	}
	if err := c.Do(ctx, "session.rewind", map[string]any{"session_id": id, "to_turn_id": to, "mode": "conversation"}, nil); err != nil {
		t.Fatalf("session.rewind: %v", err)
	}
	term.WaitFor(func(s harness.Screen) bool { return !s.ContainsFlat("Escnext-shell-read.") })
	submit(term, "e2e escnext after rewind")
	s = term.WaitFlat("Escnext-answered-after-rewind.")
	s = waitIdle(term)
	if s.ContainsFlat("expectation failed") {
		t.Fatalf("the rewound command was still in the conversation:\n%s", s.Framed())
	}
}
