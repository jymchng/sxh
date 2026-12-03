package tui

import (
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const btwScript = "testdata/scripts/btw.json"

// CMD-26 (docs/cc-parity/research/btw.md): a /btw answer taller than the
// panel's box scrolls with the arrow keys, End and Home; the footer offers
// "↑/↓ to scroll"; a second side question lists the first above it, and
// [ browses back to its answer.
func TestBtwPanelScrolls(t *testing.T) {
	atSizes(t, []size{normal, classic}, func(t *testing.T, sz size) {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts")
		}
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(btwScript)})
		term := f.start(sz)

		submit(term, "/btw what is the plan?")
		s := term.WaitFor("↑/↓ to scroll")
		if !s.Contains("Btw-answer-top.") || s.Contains("Btw-answer-bottom.") || s.Contains("+") && s.Contains(" lines") {
			t.Fatalf("first page:\n%s", s.Framed())
		}
		term.Checkpoint("btw-top")

		term.Send(harness.KeyDown)
		term.WaitFor(harness.Not("Btw-answer-top."))
		term.Send(harness.KeyEnd)
		s = term.WaitFor("Btw-answer-bottom.")
		term.Checkpoint("btw-bottom")
		term.Send(harness.KeyHome)
		term.WaitFor("Btw-answer-top.")
		term.Send(harness.KeyPgDn)
		term.WaitFor(harness.Not("Btw-answer-top."))
		term.Send(harness.KeyUp, harness.KeyPgUp)
		term.WaitFor("Btw-answer-top.")

		// A second side question lists the first; [ browses to it.
		term.Send(harness.KeyEsc)
		term.WaitFor(harness.Not("Esc to close"))
		submit(term, "/btw and the second one?")
		// Both answers are the same script text: browsing shows in the
		// footer, which loses "f to fork" (fork works on the current one).
		s = term.WaitFor("f to fork · x to clear history")
		if !s.Contains("/btw what is the plan?") || !s.Contains("⇧←/→ to browse") {
			t.Fatalf("history not listed:\n%s", s.Framed())
		}
		term.Type("[")
		term.WaitFor(func(s harness.Screen) bool {
			return s.Contains("c to copy · x to clear history") && s.Contains("Btw-answer-top.")
		})
		term.Checkpoint("btw-browse")
		term.Send(harness.KeyEsc)
		term.WaitFor(harness.Not("Esc to close"))
	})
}
