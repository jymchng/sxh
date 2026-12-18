package composer

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

func caretModel(text string, cur int, marks ...Mark) *Model {
	m := New(Options{Theme: theme.Default(), DrawCaret: true})
	m.SetValue(text)
	m.SetCursor(cur)
	if len(marks) > 0 {
		m.AddMarker(func([]rune) []Mark { return marks })
	}
	return m
}

func idx(n uint8) ansi.Color { return ansi.IndexedColor(n) }

// row is the first line of the view, its plain text and the caret cell.
func caretRowOf(t *testing.T, m *Model) (string, int) {
	t.Helper()
	lines, x, _ := m.View(100, 5)
	return lines[0], x
}

// Claude Code 2.1.341 draws the caret as a reverse cell (captures 69, 70,
// 81): a reverse space in the empty box and after the text.
func TestDrawCaretEmptyAndEnd(t *testing.T) {
	m := caretModel("", 0)
	row, x := caretRowOf(t, m)
	if !strings.HasSuffix(row, "\x1b[7m \x1b[m") || x != 2 {
		t.Fatalf("empty box %q x=%d", row, x)
	}
	m = caretModel("abc", 3)
	row, x = caretRowOf(t, m)
	if !strings.HasSuffix(row, "abc\x1b[7m \x1b[m") || x != 5 {
		t.Fatalf("end %q x=%d", row, x)
	}
	if got := ansi.Strip(row); got != "❯\u00a0abc " {
		t.Fatalf("plain %q", got)
	}
}

// The caret's cell keeps its run's style, reversed (capture 69: bold
// 220 on "l"; capture 81 k4: red on green), less a colour that would
// hide it (k1 black: the colour; k2 the colour of its background; k3 a
// white background).
func TestDrawCaretKeepsVisible(t *testing.T) {
	cases := []struct {
		name string
		sp   theme.Spec
		want string
	}{
		{"bold-warning", theme.Spec{FG: idx(220), Bold: true}, theme.Spec{FG: idx(220), Bold: true, Reverse: true}.Render("b")},
		{"k4", theme.Spec{FG: idx(168), BG: idx(72)}, theme.Spec{FG: idx(168), BG: idx(72), Reverse: true}.Render("b")},
		{"k1", theme.Spec{FG: idx(16)}, theme.Spec{Reverse: true}.Render("b")},
		{"k2", theme.Spec{FG: idx(68), BG: idx(68)}, theme.Spec{BG: idx(68), Reverse: true}.Render("b")},
		{"k3", theme.Spec{BG: idx(231)}, theme.Spec{Reverse: true}.Render("b")},
	}
	for _, c := range cases {
		sp := c.sp
		m := caretModel("abc", 1, Mark{Start: 0, End: 3, Spec: &sp})
		row, x := caretRowOf(t, m)
		if !strings.Contains(row, c.want) || x != 3 {
			t.Fatalf("%s: %q x=%d, want the cell %q", c.name, row, x, c.want)
		}
	}
}

// The caret before a virtual text stands on its first cell (capture 71:
// "X" reversed in the error colour).
func TestDrawCaretOnVirtualText(t *testing.T) {
	sp := theme.Spec{FG: idx(211)}
	m := caretModel("ab cd", 3, Mark{Start: 3, Virtual: "XY", Spec: &sp})
	row, x := caretRowOf(t, m)
	want := theme.Spec{FG: idx(211), Reverse: true}.Render("X") + sp.Render("Y")
	if !strings.Contains(row, want) || ansi.Strip(row) != "❯\u00a0ab XYcd" || x != 5 {
		t.Fatalf("%q x=%d", row, x)
	}
}

// Without DrawCaret nothing changes: the host shows the terminal cursor.
func TestNoDrawCaret(t *testing.T) {
	m := New(Options{Theme: theme.Default()})
	m.SetValue("abc")
	lines, _, _ := m.View(100, 5)
	if strings.Contains(lines[0], "\x1b[7m") {
		t.Fatalf("caret drawn: %q", lines[0])
	}
}
