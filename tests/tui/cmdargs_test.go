package tui

import (
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// CMD-53: a command's argument values are listed above the prompt as in
// Claude Code 2.1.339; no row is selected, and Tab takes the first one.
func TestCommandArgumentCompletion(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		term.Type("/tui ")
		s := term.WaitFor(harness.All("classic", "fullscreen", promptGlyph+" /tui"))
		if s.Contains(promptGlyph + " classic") {
			t.Fatalf("no row is selected until an arrow key:\n%s", s.Framed())
		}
		term.Send(harness.KeyTab)
		term.WaitFor(promptGlyph + " /tui classic")
		if len(f.turnStatuses(f.sessionID())) != 0 {
			t.Fatal("the argument menu started a turn")
		}
	})
}

// CMD-49: an unknown command, and a command of Claude Code that needs
// Anthropic's services, answer with a notice row that stays in the
// conversation; no turn starts.
func TestUnknownCommandNoticeRow(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		term.Type("/nosuchcmd")
		term.WaitFor(promptGlyph + " /nosuchcmd")
		term.Send(harness.KeyEnter)
		term.WaitFor("∷ Unknown command: /nosuchcmd")
		term.Type("/upgrade")
		term.WaitFor(promptGlyph + " /upgrade")
		term.Send(harness.KeyEnter)
		s := term.WaitFor("/upgrade isn't available with")
		if !s.Contains("∷ Unknown command: /nosuchcmd") {
			t.Fatalf("the first notice must stay:\n%s", s.Framed())
		}
		// CMD-81: /buddy is left out (owner decision 2026-12-10) and
		// answers as Claude Code 2.1.341 with its gate off; the
		// arguments get a second row (CMD-49).
		term.Type("/buddy play")
		term.WaitFor(promptGlyph + " /buddy play")
		term.Send(harness.KeyEnter)
		s = term.WaitFor("∷ Args from unknown skill: play")
		if !s.Contains("∷ Unknown command: /buddy") {
			t.Fatalf("no unknown-command row for /buddy:\n%s", s.Framed())
		}
		if len(f.turnStatuses(f.sessionID())) != 0 {
			t.Fatal("an unknown command started a turn")
		}
	})
}
