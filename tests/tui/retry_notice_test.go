package tui

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const retryNoticeScript = "testdata/scripts/retrynotice.json"

// PERM-40: blocked calls approved in /permissions while a turn runs, as
// Claude Code 2.1.341 (live, docs/cc-parity/captures/cc-2.1.341/
// retry-notice): "∷ At your next prompt, sxh will be told it may retry
// …" lands at once where the dialog closed, the running turn's answer
// comes under it, and the row stays after the turn and the next prompt,
// with the same words. The auto mode classifier is the fake provider's
// "classifier" rule, which blocks every call.
func TestRetryNoticeMidTurnStays(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(retryNoticeScript)})
	term := f.start(classic)
	// Auto mode for this session (the harness starts sessions in manual).
	c := f.d.Dial("e2e-retry-notice")
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	if _, err := c.SessionAttach(ctx, f.sessionID(), "controller"); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": f.sessionID(), "permission_mode": "auto"}, nil); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	term.WaitFor("auto mode on")

	submit(term, "e2e retry one")
	term.WaitFlat("Retry-blocked-ack.")
	s := waitIdle(term)
	dump(t, "blocked", s)

	submit(term, "e2e retry slow")
	f.d.WaitHeld("retryslow")
	term.WaitFlat("Retry-slow-working.")
	term.Type("/permissions")
	term.WaitFlat("/permissions")
	term.Send(harness.KeyEnter)
	term.WaitFor("Commands auto mode recently blocked. Approving adds no rule.")
	term.Send(harness.KeyEnter)
	s = term.WaitFlat("esc to approve 1 blocked call")
	dump(t, "marked", s)
	term.Send(harness.KeyEsc)
	const row = "∷ At your next prompt, sxh will be told it may retry sh -c 'echo retry-one'."
	s = term.WaitFlat(row)
	dump(t, "noticed", s)
	if n, w := s.Row("may retry"), s.Row("Retry-slow-working."); n < 0 || w < n {
		t.Fatalf("the running turn's live text (row %d) must come under the notice (row %d):\n%s", w, n, s.Framed())
	}
	// Approving is an outcome, not a dismissal (Claude Code 2.1.341).
	if s.ContainsFlat("dialog dismissed") {
		t.Fatalf("approval shown as a dismissal:\n%s", s.Framed())
	}

	f.d.Release("retryslow")
	term.WaitFlat("Retry-slow-done.")
	s = waitIdle(term)
	dump(t, "turn-end", s)
	if n, a := s.Row("may retry"), s.LastRow("Retry-slow-done."); n < 0 || a < n || s.Row("e2e retry slow") > n {
		t.Fatalf("the notice (row %d) must stay where the dialog closed, above the answer (row %d):\n%s", n, a, s.Framed())
	}

	// The note for the model joins this prompt's user message (Claude
	// Code merges consecutive user messages); the scripted reply does
	// not echo it, so the screen shows only what the TUI draws.
	submit(term, "e2e retry next")
	term.WaitFlat("Retry-next-done.")
	s = waitIdle(term)
	dump(t, "next", s)
	if !s.ContainsFlat(row) || s.ContainsFlat("Permission granted") || s.ContainsFlat("Told sxh") {
		t.Fatalf("after the next prompt the notice stays, with its words:\n%s", s.Framed())
	}
}
