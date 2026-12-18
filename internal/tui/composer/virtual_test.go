package composer

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func virtualModel(text string, cur int, marks ...Mark) *Model {
	m := New(Options{})
	m.SetValue(text)
	m.SetCursor(cur)
	m.AddMarker(func([]rune) []Mark { return marks })
	return m
}

// A virtual text: a tab drawn as four spaces, a control character
// dropped, the caret before it on its first cell, one at the end drawn
// after the draft (capture 71-2.1.341-prompt-fill-virtual-text).
func TestVirtualTextCaretAndControls(t *testing.T) {
	m := virtualModel("ab cd", 3,
		Mark{Start: 3, Virtual: "XY"}, Mark{Start: 5, Virtual: "<end>"}, Mark{Start: 0, Virtual: "\tT\a"})
	lines, x, y := m.View(98, 5)
	if got := ansi.Strip(lines[0]); got != "❯\u00a0    Tab XYcd<end>" || x != 10 || y != 0 {
		t.Fatalf("row %q caret %d,%d (capture: x=10)", got, x, y)
	}
}

// A newline in a virtual text ends the row; the rest goes on the next,
// indented (capture 72).
func TestVirtualTextNewline(t *testing.T) {
	m := virtualModel("aaaa bbbb", 9, Mark{Start: 5, Virtual: "L1\nL2"})
	lines, x, y := m.View(98, 5)
	got := ansi.Strip(strings.Join(lines, "\n"))
	if got != "❯\u00a0aaaa L1\n  L2bbbb" || x != 8 || y != 1 {
		t.Fatalf("rows %q caret %d,%d (capture: 8, second row)", got, x, y)
	}
}

// A virtual text counts in the soft wrap (capture 73): at the text width
// of 96 (100 columns) the line fits without it and wraps with it.
func TestVirtualTextWraps(t *testing.T) {
	text := strings.Repeat("x", 40) + " " + strings.Repeat("w", 40) + " yyyy zzzz"
	m := virtualModel(text, 0, Mark{Start: 10, Virtual: strings.Repeat("V", 13)})
	lines, x, _ := m.View(100, 5)
	if len(lines) != 2 || ansi.Strip(lines[1]) != "  yyyy zzzz" || x != 2 {
		t.Fatalf("rows %q caret %d", ansi.Strip(strings.Join(lines, "\n")), x)
	}
}

// Up and Down keep the caret's column counting the virtual texts, as
// Claude Code 2.1.341 (capture 78): on "c" past a 4-column virtual text
// the caret is at column 6, and Down lands on "6"; Up comes back to "c".
func TestVirtualTextUpDownColumn(t *testing.T) {
	m := virtualModel("abcdefgh\n0123456789", 2, Mark{Start: 1, Virtual: "VVVV"})
	m.View(98, 5)
	_, x, _ := m.View(98, 5)
	if x != 8 { // "❯ " + "a" + "VVVV" + "b", on "c"
		t.Fatalf("caret x = %d, want 8", x)
	}
	if !m.moveVisual(1) {
		t.Fatal("no move down")
	}
	if got := m.Cursor(); got != 9+6 { // "0123456789" from 9, column 6
		t.Fatalf("down: cursor %d, want %d", got, 15)
	}
	if !m.moveVisual(-1) || m.Cursor() != 2 {
		t.Fatalf("up: cursor %d, want 2", m.Cursor())
	}
}
