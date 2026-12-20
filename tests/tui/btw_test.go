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
		term.WaitFor(harness.Not("esc to close"))
		submit(term, "/btw and the second one?")
		// Both answers are the same script text: browsing shows in the
		// footer, which loses "f to fork" (fork works on the current one).
		s = term.WaitFor("f to fork · x to clear history")
		if !s.Contains("/btw what is the plan?") || !s.Contains("tab to browse") {
			t.Fatalf("history not listed:\n%s", s.Framed())
		}
		term.Send(harness.KeyTab) // "tab to browse" (2.1.341)
		term.WaitFor(func(s harness.Screen) bool {
			return s.Contains("c to copy · x to clear history") && s.Contains("Btw-answer-top.")
		})
		term.Checkpoint("btw-browse")
		term.Send(harness.KeyEsc)
		term.WaitFor(harness.Not("esc to close"))
	})
}

// CMD-81 (Claude Code 2.1.341, live:
// docs/cc-parity/captures/cc-2.1.341/btw-pane): /btw is a modal pane
// under a ▔ rule that replaces the prompt and the footer. Idle, typed keys
// go to the pane and are dropped; mid-turn the spinner row stays right
// above the rule and Esc closes the pane, not the turn.
func TestBtwPaneIdleAndMidTurn(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)

	submit(term, "/btw what is up")
	// The answer lands first: a question closed before its answer is not
	// kept, and the mid-turn pane below browses this one.
	s := term.WaitFlat("(fake) what is up")
	term.Checkpoint("idle")
	if !s.Contains("▔▔▔▔") || s.Contains("? for shortcuts") || s.Row(promptGlyph) >= 0 {
		t.Fatalf("not a pane under a ▔ rule:\n%s", s.Framed())
	}
	term.Type("qw")
	term.Send(harness.KeyEsc)
	s = term.WaitFor(harness.Not("esc to close"))
	if s.Contains(promptGlyph + " qw") {
		t.Fatalf("typed keys reached the prompt:\n%s", s.Framed())
	}

	submit(term, "e2e stream")
	f.d.WaitHeld("stream")
	term.WaitFlat(streamFirstChunk)
	submit(term, "/btw and now?")
	s = term.WaitFor(func(s harness.Screen) bool {
		return s.Contains("tab to browse") && !s.Contains("esc to interrupt")
	})
	term.Checkpoint("midturn")
	rule := s.Row("▔▔▔▔")
	if rule < 1 || !s.Contains("/btw what is up") {
		t.Fatalf("no rule or no history:\n%s", s.Framed())
	}
	term.Send(harness.KeyEsc)
	term.WaitFor(harness.Not("tab to browse"))
	f.d.Release("stream")
	term.WaitFlat(streamCompleteMark)
}

// CMD-130 (Claude Code 2.1.353, live:
// docs/cc-parity/captures/cc-2.1.353/btw): the answer is drawn as the
// transcript draws Markdown (bold without its stars, a table as a box);
// a reply that is a tool call answers Claude Code's text, which can be
// copied but not forked; `f` records `/btw <question>` with the fork's
// name, the question's first three words.
func TestBtwMarkdownToolCallAndFork(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(btwScript)})
	term := f.start(normal)

	// A local command's record is conversation enough to fork from, as
	// in Claude Code. It joins the next request's user message (Claude
	// Code merges consecutive user messages), so the script matches the
	// question at the end of that text.
	submit(term, "/btw")
	term.WaitFlat("Usage: /btw <your question>")

	submit(term, "/btw e2e btw markdown")
	s := term.WaitFor(func(s harness.Screen) bool {
		return s.Contains("f to fork") && s.Contains("└─────┴─────┘")
	})
	term.Checkpoint("markdown")
	if !s.Contains("    The codeword is marmalade with emphasis.") || !s.Contains("    │ 1   │ 2   │") || s.Contains("**") {
		t.Fatalf("the answer is not drawn as Markdown:\n%s", s.Framed())
	}
	term.Send(harness.KeyEsc)
	term.WaitFor(harness.Not("esc to close"))

	submit(term, "/btw e2e btw tool")
	s = term.WaitFlat("(Side questions can't run tools. Claude tried to call Read instead of answering directly.")
	term.Checkpoint("tool-call")
	if !s.Contains("c to copy") || s.Contains("f to fork") {
		t.Fatalf("a tool call's text offers a fork, or no copy:\n%s", s.Framed())
	}
	term.Send(harness.KeyEsc)
	term.WaitFor(harness.Not("esc to close"))

	// Bare /btw reopens the last kept answer: the tool call's is not kept.
	submit(term, "/btw")
	term.WaitFor(func(s harness.Screen) bool {
		return s.Contains("f to fork") && s.Contains("└─────┴─────┘")
	})
	term.Type("f")
	s = term.WaitFlat("⑂ forked e2e-btw-markdown (")
	term.Checkpoint("forked")
	if !s.Contains(promptGlyph + " /btw e2e btw markdown") {
		t.Fatalf("the fork is not recorded under the question:\n%s", s.Framed())
	}
}
