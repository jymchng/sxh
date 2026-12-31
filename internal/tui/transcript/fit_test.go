package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// fitPrefix must agree with term.Width and ansi.Truncate (which scan the
// whole string) on every prefix it cuts.
func TestFitPrefixMatchesWidth(t *testing.T) {
	samples := []string{
		"", "abc", "a\tb", "été", "界界a界", "👩‍👩‍👧 family", "ẍy",
		"ﾊﾝｶｸ", "한국어 텍스트", "mixed 界 é 👍🏽 end", strings.Repeat("ab界", 30),
	}
	for _, s := range samples {
		for w := 0; w <= term.Width(s)+2; w++ {
			n, cells, all := fitPrefix(s, w)
			if got := term.Width(s[:n]); got != cells || cells > w {
				t.Fatalf("%q w=%d: prefix %q is %d cells, reported %d", s, w, s[:n], got, cells)
			}
			if all != (n == len(s)) || all != (term.Width(s) <= w) {
				t.Fatalf("%q w=%d: all=%v n=%d", s, w, all, n)
			}
			if want := ansi.Truncate(s, w, ""); !all && len(want) != n {
				t.Fatalf("%q w=%d: cut at %d, ansi.Truncate at %d", s, w, n, len(want))
			}
		}
	}
}

// A 1 MB single line renders in time linear in its length (TERM-25).
func TestHugeLineRendersFast(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	p := strings.Repeat("A", 1<<20)
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "run_script", map[string]any{"script": p})
	f.result("T1", "c1", p, false)
	// A running shell command shows its command as the group's hint.
	f.call("T1", "c2", "Bash", map[string]any{"command": p})
	start := time.Now()
	lines := m.View(f.s, 40, 12, opts())
	// Collapsed: a two-row header and a one-row preview of the output,
	// then the group and its hint.
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("collapsed 1 MB render took %v", d)
	}
	for _, l := range lines {
		if ansi.StringWidth(l) > 40 {
			t.Fatalf("line wider than 40: %d", ansi.StringWidth(l))
		}
	}
	s := ansi.Strip(strings.Join(lines, "\n"))
	if tall := ansi.Strip(strings.Join(m.View(f.s, 40, 40, opts()), "\n")); !strings.Contains(tall, `run_script({"script":"AAA`) || !strings.Contains(s, "…") {
		t.Fatalf("header and cut marker:\n%s", s)
	}
	if !strings.Contains(s, "⎿  $ AAAA") {
		t.Fatalf("group hint:\n%s", s)
	}
}

// Styled text (item overrides return pre-rendered lines) is measured
// without its escape sequences: a 40-column line was cut at "Running in
// th" when SGR parameters counted as cells.
func TestFitPrefixSkipsEscapes(t *testing.T) {
	line := "  \x1b[38;5;248m⎿\x1b[m  \x1b[38;5;248mRunning in the background (↓ to manage)\x1b[m"
	samples := []string{
		line,
		"\x1b]8;;https://example.com\x07link\x1b]8;;\x07 after",
		"\x1b]8;;https://example.com\x1b\\st link\x1b]8;;\x1b\\ end",
		"\x1b[1mbold\x1b[22m 界 \x1b[7mrev\x1b[27m",
	}
	for _, s := range samples {
		for w := 0; w <= term.Width(s)+2; w++ {
			n, cells, all := fitPrefix(s, w)
			if got := term.Width(s[:n]); got != cells || cells > w {
				t.Fatalf("%q w=%d: prefix %q is %d cells, reported %d", s, w, s[:n], got, cells)
			}
			if all != (term.Width(s) <= w) {
				t.Fatalf("%q w=%d: all=%v", s, w, all)
			}
		}
	}
	if n, _, _ := fitPrefix(line, 40); !strings.Contains(line[:n], "(↓ to man") {
		t.Fatalf("40 cells cut the line at %q", line[:n])
	}
}
