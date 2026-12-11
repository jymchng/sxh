package term

import (
	"slices"
	"strings"
	"testing"
)

func TestWidth(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"漢字", 4},
		{"日本語abc", 9},
		{family, 2},
		{flagJP, 2},
		{eAcute, 1},
		{"caf" + eAcute, 4},
		{"\x1b[31mred\x1b[0m", 3},
		{"\x1b]8;;https://x.example\x1b\\link\x1b]8;;\x1b\\", 4},
		{"⏵⏵", 2},
	}
	for _, c := range cases {
		if got := Width(c.in); got != c.want {
			t.Errorf("Width(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestTruncate(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want string
	}{
		{"hello", 10, "hello"},
		{"hello", 5, "hello"},
		{"hello world", 5, "hell…"},
		{"hello", 0, ""},
		{"hello", -3, ""},
		{"hello", 1, "…"},
		{"漢字漢字", 5, "漢字…"},
		{"漢字漢字", 4, "漢…"}, // the second wide rune does not fit beside the ellipsis
		{family + family + family, 3, family + "…"},
		{flagJP + flagJP, 3, flagJP + "…"},
		{eAcute + eAcute + eAcute, 2, eAcute + "…"},
	}
	for _, c := range cases {
		got := Truncate(c.in, c.w)
		if got != c.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
		if c.w > 0 && Width(got) > c.w {
			t.Errorf("Truncate(%q, %d) width %d > %d", c.in, c.w, Width(got), c.w)
		}
	}
	// ANSI styling survives and does not count towards the width.
	styled := "\x1b[1mbold text\x1b[0m"
	if got := Truncate(styled, 5); Width(got) != 5 || !strings.HasPrefix(got, "\x1b[1m") || StripANSI(got) != "bold…" {
		t.Errorf("Truncate(styled) = %q", got)
	}
}

func TestTruncateWith(t *testing.T) {
	if got := TruncateWith("hello world", 8, "..."); got != "hello..." {
		t.Errorf("TruncateWith ... = %q", got)
	}
	if got := TruncateWith("hello world", 2, "..."); got != "he" {
		t.Errorf("TruncateWith tail wider than w = %q, want %q", got, "he")
	}
	if got := TruncateWith("hi", 5, "..."); got != "hi" {
		t.Errorf("TruncateWith fits = %q", got)
	}
	if got := TruncateWith("hi", 0, "..."); got != "" {
		t.Errorf("TruncateWith w=0 = %q", got)
	}
}

func TestWrap(t *testing.T) {
	cases := []struct {
		name string
		in   string
		w    int
		want []string
	}{
		{"empty", "", 10, []string{""}},
		{"fits", "hello", 10, []string{"hello"}},
		{"word break", "hello world foo", 11, []string{"hello world", "foo"}},
		{"trailing spaces trimmed at soft break", "aaa bbb ccc", 4, []string{"aaa", "bbb", "ccc"}},
		{"hard newline kept", "ab\ncd", 10, []string{"ab", "cd"}},
		{"long word hard-broken", "abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		{"zero width treated as one", "ab", 0, []string{"a", "b"}},
		{"combining mark stays with its base", eAcute + eAcute, 1, []string{eAcute, eAcute}},
		{"decomposed accent at the hard break", "caf" + eAcute + "caf" + eAcute, 4, []string{"caf" + eAcute, "caf" + eAcute}},
		{"hard newline then mark is not moved", "a\n\u0301b", 5, []string{"a", "\u0301b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Wrap(c.in, c.w); !slices.Equal(got, c.want) {
				t.Errorf("Wrap(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
			}
		})
	}
}

// TestWrapGraphemes checks that wrapping wide and multi-rune clusters
// keeps every line within the width and never splits a cluster.
func TestWrapGraphemes(t *testing.T) {
	inputs := []string{
		"漢字漢字漢字漢字",
		strings.Repeat(family, 5),
		strings.Repeat(flagJP, 5),
		strings.Repeat(eAcute, 9),
		"mixed 漢字 and " + family + " with " + flagJP + " flags and caf" + eAcute + " text",
	}
	for _, in := range inputs {
		for w := 2; w <= 12; w++ {
			lines := Wrap(in, w)
			for _, l := range lines {
				if Width(l) > w {
					t.Errorf("Wrap(%q, %d): line %q is %d cells", in, w, l, Width(l))
				}
			}
			// Clusters are never split: removing the soft breaks (and
			// the spaces they consumed) gives back the input's clusters.
			joined := strings.Join(lines, "")
			if strings.ReplaceAll(joined, " ", "") != strings.ReplaceAll(in, " ", "") {
				t.Errorf("Wrap(%q, %d) lost or split content: %q", in, w, lines)
			}
			for _, l := range lines {
				if strings.HasPrefix(l, zwj) || strings.HasSuffix(l, zwj) || strings.HasPrefix(l, "́") {
					t.Errorf("Wrap(%q, %d) split a cluster: %q", in, w, lines)
				}
			}
		}
	}
}

func TestWrapIndent(t *testing.T) {
	got := WrapIndent("one two three four five", 12, "● ", "  ")
	want := []string{"● one two", "  three four", "  five"}
	if !slices.Equal(got, want) {
		t.Errorf("WrapIndent = %q, want %q", got, want)
	}
	for _, l := range got {
		if Width(l) > 12 {
			t.Errorf("line %q wider than 12", l)
		}
	}
	// A wider continuation prefix decides the available width for all lines.
	got = WrapIndent("aaaa bbbb", 8, "-", "    ")
	want = []string{"-aaaa", "    bbbb"}
	if !slices.Equal(got, want) {
		t.Errorf("WrapIndent wide cont = %q, want %q", got, want)
	}
	// Hard newlines become continuation lines.
	got = WrapIndent("first\nsecond", 20, "⎿  ", "   ")
	want = []string{"⎿  first", "   second"}
	if !slices.Equal(got, want) {
		t.Errorf("WrapIndent newline = %q, want %q", got, want)
	}
	// CJK under a prefix stays within the width.
	for _, l := range WrapIndent("漢字漢字漢字漢字漢字", 9, "❯ ", "  ") {
		if Width(l) > 9 {
			t.Errorf("CJK line %q is %d cells", l, Width(l))
		}
	}
	// A prefix wider than the width still makes progress.
	if got := WrapIndent("abc", 2, ">>>", ">>>"); len(got) != 3 {
		t.Errorf("WrapIndent narrow = %q, want 3 lines", got)
	}
}

func TestPad(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want string
	}{
		{"ab", 4, "ab  "},
		{"漢", 4, "漢  "},
		{family, 3, family + " "},
		{eAcute, 2, eAcute + " "},
		{"abcdef", 4, "abc…"},
		{"abcd", 4, "abcd"},
	}
	for _, c := range cases {
		got := PadRight(c.in, c.w)
		if got != c.want {
			t.Errorf("PadRight(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
		if Width(got) != c.w {
			t.Errorf("PadRight(%q, %d) width %d", c.in, c.w, Width(got))
		}
	}
	if got := PadLeft("漢", 4); got != "  漢" {
		t.Errorf("PadLeft = %q", got)
	}
	if got := PadLeft("abcdef", 4); got != "abcdef" {
		t.Errorf("PadLeft wider = %q", got)
	}
}

func TestHomeRel(t *testing.T) {
	cases := []struct{ p, home, want string }{
		{"/home/ana/src/sxh", "/home/ana", "~/src/sxh"},
		{"/home/ana", "/home/ana", "~"},
		{"/home/ana/x", "/home/ana/", "~/x"},
		{"/home/anabel/x", "/home/ana", "/home/anabel/x"},
		{"/etc/passwd", "/home/ana", "/etc/passwd"},
		{"/home/ana/x", "", "/home/ana/x"},
		{"", "/home/ana", ""},
		{"/home/ana/項目", "/home/ana", "~/項目"},
	}
	for _, c := range cases {
		if got := HomeRel(c.p, c.home); got != c.want {
			t.Errorf("HomeRel(%q, %q) = %q, want %q", c.p, c.home, got, c.want)
		}
	}
}

func TestElidePath(t *testing.T) {
	cases := []struct {
		p    string
		w    int
		want string
	}{
		{"~/src/sxh", 20, "~/src/sxh"},
		{"~/a/b/c/sandbox", 13, "~/…/c/sandbox"},
		{"~/a/b/c/sandbox", 12, "~/…/sandbox"},
		{"/var/lib/sxh/workspaces/demo", 15, "/…/demo"},
		{"/var/lib/sxh/workspaces/demo", 20, "/…/workspaces/demo"},
		{"rel/dir/name", 9, "…/name"},
		{"~/a/very-long-final-segment", 10, "very-long…"},
		{"~/a/b", 0, ""},
		{"~/项目/代码/沙盒", 10, "~/…/沙盒"},
		{"~/x/" + family + family, 6, family + family}, // the last segment alone fits
	}
	for _, c := range cases {
		got := ElidePath(c.p, c.w)
		if got != c.want {
			t.Errorf("ElidePath(%q, %d) = %q, want %q", c.p, c.w, got, c.want)
		}
		if Width(got) > c.w && c.w >= 0 {
			t.Errorf("ElidePath(%q, %d) width %d", c.p, c.w, Width(got))
		}
	}
}

func TestLinesAndStripANSI(t *testing.T) {
	if got := Lines(""); len(got) != 1 || got[0] != "" {
		t.Errorf("Lines(\"\") = %q", got)
	}
	if got := Lines("a\nb\n"); !slices.Equal(got, []string{"a", "b", ""}) {
		t.Errorf("Lines = %q", got)
	}
	if got := StripANSI("\x1b[1;31mhi\x1b[0m 漢"); got != "hi 漢" {
		t.Errorf("StripANSI = %q", got)
	}
}

func TestWrapWordsKeepsHyphenatedWords(t *testing.T) {
	got := WrapWords("cd /home/sxh-user1/work now", 16)
	want := []string{"cd", "/home/sxh-user1/", "work now"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("WrapWords = %q, want %q", got, want)
	}
	if got := WrapWords("a 2c7464c8-ce0e-4ca3", 12); got[0] != "a" || got[1] != "2c7464c8-ce0" {
		t.Fatalf("long word = %q", got)
	}
}
