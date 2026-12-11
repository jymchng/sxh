package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// row is the screen's row i, "" past its end.
func row(s harness.Screen, i int) string {
	if i < 0 || i >= len(s.Lines) {
		return ""
	}
	return s.Lines[i]
}

func isRule(l string) bool { return strings.HasPrefix(l, "────") }

// TERM-11 (owner decision 2026-12-11): no minimum terminal size, as
// Claude Code 2.1.341 (live, captures cc-2.1.341/small). The composer
// block (rule, input, rule, footer) gets at most half the rows less one,
// cut from its end; the conversation draws in the rest; keys keep
// working; a permission prompt on a short screen scrolls to its end
// under "↑ N more lines", its key row last.
func TestSmallTerminal(t *testing.T) {
	f := newFixture(t)
	term := f.start(size{40, 24})
	submit(term, "e2e hello")
	term.WaitFlat("scripted fake provider.")
	waitIdle(term)

	cases := []struct {
		rows  int
		check func(s harness.Screen) bool
	}{
		// 5 rows for the block: all four rows. Under tmux the footer has a
		// second row (the focus-events notice), so the block starts at
		// row 7 there and at row 8 elsewhere; it never takes more than 5.
		{12, func(s harness.Screen) bool {
			for i := 7; i <= 8; i++ {
				if isRule(row(s, i)) && strings.HasPrefix(row(s, i+1), "❯") && isRule(row(s, i+2)) && row(s, i+3) != "" {
					return true
				}
			}
			return false
		}},
		// 3 rows: the footer goes.
		{8, func(s harness.Screen) bool {
			return isRule(row(s, 5)) && strings.HasPrefix(row(s, 6), "❯") && isRule(row(s, 7))
		}},
		// 1 row: the upper rule alone.
		{5, func(s harness.Screen) bool { return isRule(row(s, 4)) && !strings.HasPrefix(row(s, 3), "❯ ") }},
		// None: the conversation only.
		{3, func(s harness.Screen) bool { return !isRule(row(s, 2)) && !s.Contains("too small") }},
	}
	for _, c := range cases {
		term.Resize(40, c.rows)
		term.WaitFor(func(s harness.Screen) bool { return s.Rows == c.rows && len(s.Lines) == c.rows && c.check(s) })
		term.Checkpoint("main-" + size{40, c.rows}.String())
	}

	// Typing works at 3 rows; the draft shows once there is room.
	term.Type("draft")
	term.Resize(40, 8)
	term.WaitFor(func(s harness.Screen) bool { return s.Rows == 8 && strings.HasPrefix(row(s, 6), "❯ draft") })
	term.Send(harness.Ctrl('u'))
	term.Resize(40, 24)
	waitIdle(term)

	// A permission prompt at 9 rows: "Do you want to proceed?", one
	// option (9-8), the count of rows cut above, the key row last.
	askShell(t, term)
	term.Resize(40, 9)
	// Under tmux the focus-events notice takes the last row, so the
	// prompt sits one row higher there.
	s := term.WaitFor(func(s harness.Screen) bool {
		if s.Rows != 9 || len(s.Lines) != 9 {
			return false
		}
		for q := 4; q <= 5; q++ {
			if strings.Contains(row(s, q), permissionQuestion) && strings.Contains(row(s, q+1), "❯ 1. Yes") &&
				strings.Contains(row(s, q+2), "more line") && strings.Contains(row(s, q+3), "esc to") {
				return true
			}
		}
		return false
	})
	term.Checkpoint("permission-40x9")
	if optionNo.MatchString(s.String()) {
		t.Fatalf("the options past the first should be cut:\n%s", s.Framed())
	}
	term.Resize(40, 24)
	term.WaitFor(harness.All(optionYes, optionNo))
	term.Send(harness.KeyEnter)
	term.WaitGone(permissionQuestion)
}
