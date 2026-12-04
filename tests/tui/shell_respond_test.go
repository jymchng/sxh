package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// COMP-19, Claude Code 2.1.336 (docs/cc-parity/midturn-queue.md §6): a
// "!" command typed on an idle session runs, shows `! cmd` and its
// output, and a model turn answers it without a prompt row of its own.
func TestShellCommandIsAnswered(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	submit(term, "!echo IDLE-c")
	term.WaitFlat("⎿IDLE-c")
	// The fake provider echoes the last user message: the command's
	// output block, as the model gets it.
	term.WaitFlat("(fake)<bash-input>echo IDLE-c</bash-input>")
	term.WaitFlat("<bash-stdout>IDLE-c</bash-stdout><bash-stderr></bash-stderr>")
	s := waitIdle(term)
	if s.Contains(promptGlyph+" ! echo") || s.Contains(promptGlyph+" <bash") || strings.Count(s.String(), "! echo IDLE-c") != 1 {
		t.Fatalf("the answering turn drew a prompt row:\n%s", s.Framed())
	}
}

// COMP-19: Esc while a "!" command runs stops it; nothing is recorded,
// no turn follows, and the command is back in the composer in shell mode.
func TestShellEscStopsCommand(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	submit(term, "!sleep 30; echo SLEPT")
	term.WaitFlat("Running")
	term.WaitFlat(hintInterrupt)
	term.Send(harness.KeyEsc)
	s := term.WaitFor(func(s harness.Screen) bool {
		return !s.Contains("Running") && s.Contains("! for shell mode") && s.Contains("sleep 30; echo SLEPT")
	})
	if s.Contains("⎿  SLEPT") || s.Contains("(fake)") {
		t.Fatalf("the stopped command left output or a turn:\n%s", s.Framed())
	}
}
