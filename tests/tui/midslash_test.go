package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// COMP-15: the "/" command menu later in the input, as Claude Code
// 2.1.341's fullscreen renderer
// (docs/cc-parity/captures/cc-2.1.341/midinput-slash/): it opens after a
// leading slash command too, with no row selected and no ghost text;
// Tab completes the word; Enter with no row selected sends the prompt
// as typed.
func TestMidInputSlashMenu(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)

		const draft = "/goal finish the task /us"
		term.Type(draft)
		s := term.WaitFor(harness.All("/usage", promptGlyph+" "+draft))
		if s.Contains(promptGlyph + " /usage") {
			t.Fatalf("no row is selected until an arrow key:\n%s", s.Framed())
		}
		if s.Contains(draft + "age") {
			t.Fatalf("ghost text after the caret:\n%s", s.Framed())
		}
		menu, prompt := s.LastRow("  /usage"), s.LastRow(promptGlyph+" "+draft)
		if menu < 0 || menu >= prompt {
			t.Fatalf("the menu row (%d) must be above the composer (%d):\n%s", menu, prompt, s.Framed())
		}
		term.Checkpoint("menu")

		// Down marks the row.
		term.Send(harness.KeyDown)
		term.WaitFor(promptGlyph + " /usage")

		// Tab replaces the word and adds a space; the menu closes.
		term.Send(harness.KeyTab)
		s = term.WaitFor(harness.All(promptGlyph+" /goal finish the task /usage", harness.Not("Show session cost")))
		if len(f.turnStatuses(f.sessionID())) != 0 {
			t.Fatalf("the menu started a turn:\n%s", s.Framed())
		}
		term.Checkpoint("completed")

		// In a prompt: Enter with no row selected sends it as typed.
		for range len("/goal finish the task /usage ") {
			term.Send(harness.KeyBackspace)
		}
		term.Type("fix it /us")
		s = term.WaitFor(harness.All("  /usage", promptGlyph+" fix it /us"))
		if s.Contains(promptGlyph + " /usage") {
			t.Fatalf("no row is selected until an arrow key:\n%s", s.Framed())
		}
		term.Send(harness.KeyEnter)
		s = term.WaitFlat("(fake) fix it /us")
		if strings.Contains(s.String(), "fix it /usage") {
			t.Fatalf("Enter completed the word instead of sending the prompt:\n%s", s.Framed())
		}
		waitIdle(term)
	})
}
