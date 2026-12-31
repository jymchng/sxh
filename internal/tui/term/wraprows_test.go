package term

import (
	"strings"
	"testing"
)

// As Claude Code 2.1.358 wraps (live, gen-oddscreen.py scrask2 and
// scrask4 at 44 columns).
func TestWrapRows(t *testing.T) {
	w := func(n int) string { return strings.Repeat("w", n) }
	typed := "a long answer that has to wrap past the edge of a narrow pane and " + w(50)
	for _, c := range []struct {
		text string
		cols int
		want string
	}{
		{typed, 34, "a long answer that has to wrap |past the edge of a narrow pane and|" + w(33) + "|" + w(17)},
		{typed, 35, "a long answer that has to wrap past|the edge of a narrow pane and |" + w(35) + "|" + w(15)},
		{typed, 30, "a long answer that has to wrap|past the edge of a narrow |pane and " + w(21) + "|" + w(29)},
		{typed, 31, "a long answer that has to wrap |past the edge of a narrow pane |and " + w(27) + "|" + w(23)},
		// A full row leaves the next one a cell less.
		{strings.TrimSpace(strings.Repeat("b ", 8)), 5, "b b b|b b |b b b"},
		{"see /home/sxh-user1/x", 12, "see /home/sx|h-user1/x"},
		{"a well-known word", 8, "a well-k|nown |word"},
		{" x ", 10, " x "},
		{"a\n\nb", 10, "a||b"},
		{"", 10, ""},
	} {
		rs := []rune(c.text)
		var got []string
		for _, r := range WrapRows(rs, c.cols) {
			got = append(got, string(rs[r[0]:r[1]]))
		}
		if g := strings.Join(got, "|"); g != c.want {
			t.Errorf("%q at %d:\n%s\nwant\n%s", c.text, c.cols, g, c.want)
		}
	}
}
