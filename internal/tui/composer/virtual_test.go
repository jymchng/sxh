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
	if got := ansi.Strip(lines[0]); got != "❯     Tab XYcd<end>" || x != 10 || y != 0 {
		t.Fatalf("row %q caret %d,%d (capture: x=10)", got, x, y)
	}
}

// A newline in a virtual text ends the row; the rest goes on the next,
// indented (capture 72).
func TestVirtualTextNewline(t *testing.T) {
	m := virtualModel("aaaa bbbb", 9, Mark{Start: 5, Virtual: "L1\nL2"})
	lines, x, y := m.View(98, 5)
	got := ansi.Strip(strings.Join(lines, "\n"))
	if got != "❯ aaaa L1\n  L2bbbb" || x != 8 || y != 1 {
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
