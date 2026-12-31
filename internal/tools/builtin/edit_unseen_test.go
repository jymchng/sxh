package builtin

import (
	"fmt"
	"strings"
	"testing"
)

// Claude Code 2.1.354's answers (live, parity harness zedit; capture
// docs/cc-parity/captures/cc-2.1.354/told).
func TestUnseenEditNote(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "line %d text\n", i)
	}
	file := b.String()
	lines := func(from, to int, shift int) string {
		var b strings.Builder
		for i := from; i <= to; i++ {
			fmt.Fprintf(&b, "\n%d\tline %d text", i+shift, i)
		}
		return b.String()
	}
	top := lines(1, 3, 0) + "\n..."
	const mark = "\n[your edit]"
	if got := unseenEditNote("alpha\n", "alpha", "beta", false); got != "" {
		t.Errorf("an edit of the only line has no note: %q", got)
	}
	for _, c := range []struct {
		name, file, old, repl, want string
		all                         bool
	}{
		{"whole lines", file, "line 30 text\n", "A\nB\nC\n", top + lines(27, 29, 0) + mark + lines(31, 33, 2), false},
		{"a part of a line", file, "30 text\nline 31 text\nline 32", "30 text!\nfull line\nline 32", top + lines(27, 29, 0) + "\n30\tline 30 text!" + mark + lines(32, 34, 0), false},
		{"a deletion", file, "line 30 text\n", "", top + lines(27, 29, 0) + lines(31, 33, -1), false},
		{"an insertion", file, "line 30 text\n", "line 30 text\nadded\n", top + lines(28, 30, 0) + mark + lines(31, 33, 1), false},
		{"the first line", file, "line 1 text\n", "NEW\n", mark + lines(2, 4, 0), false},
		{"line 2", file, "line 2 text", "NEW", lines(1, 1, 0) + mark + lines(3, 5, 0), false},
		{"line 7", file, "line 7 text", "NEW", lines(1, 6, 0) + mark + lines(8, 10, 0), false},
		{"line 8", file, "line 8 text", "NEW", top + lines(5, 7, 0) + mark + lines(9, 11, 0), false},
		{"the last line", file, "line 60 text", "NEW", top + lines(57, 59, 0), false},
		{"no newline at the end", "one\ntwo", "two", "three", "\n1\tone", false},
		{"a long line", strings.Repeat("a", 3000) + "\nb\n", "b", "c", "\n1\t" + strings.Repeat("a", 200) + "\u2026 [+2800 chars]", false},
		{"every line", file, "text", "TEXT", strings.ReplaceAll(lines(1, 30, 0), "text", "TEXT") + "\n...", true},
		{"a line in ten", file, "0 text", "0 TEXT", strings.ReplaceAll(top+lines(7, 13, 0)+"\n..."+lines(17, 23, 0)+"\n..."+lines(27, 33, 0)+"\n..."+lines(37, 42, 0)+"\n...", "0 text", "0 TEXT"), true},
	} {
		if got := unseenEditNote(c.file, c.old, c.repl, c.all); got != unseenEditHead+c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, unseenEditHead+c.want)
		}
	}
}
