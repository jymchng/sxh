package transcript

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// REND-22 (Claude Code maxProseWidth): prose (paragraphs, headings, lists,
// blockquotes) wraps at the cap in a wide terminal; code blocks and
// tables keep the full width; the text itself is unchanged.
func TestMaxProseWidthWrapsProseOnly(t *testing.T) {
	render := func(src string, w, cap int) []string {
		return strip(renderLines(renderMarkdown(term.Sanitize(src, term.Prose), w, theme.Default(), term.Unicode, mdOpts{maxProse: cap}), theme.Spec{}))
	}
	long := strings.TrimSpace(strings.Repeat("word ", 30)) // 149 columns
	code := strings.Repeat("c", 90)
	src := "# " + long + "\n\n" + long + "\n\n- " + long + "\n\n> " + long + "\n\n```\n" + code + "\n```\n\n| h |\n|---|\n| " + strings.Repeat("t", 70) + " |"
	for _, l := range render(src, 120, 40) {
		switch {
		case strings.HasPrefix(l, "c"):
			if l != code {
				t.Errorf("a code block keeps the full width: %q", l)
			}
		case strings.ContainsAny(l, "│┌└├"):
			// The table keeps the full width (wider than the cap).
		default:
			if term.Width(l) > 40 {
				t.Errorf("prose wider than the cap: %d %q", term.Width(l), l)
			}
		}
	}
	tableWide := false
	for _, l := range render(src, 120, 40) {
		if strings.Contains(l, strings.Repeat("t", 70)) {
			tableWide = true
		}
	}
	if !tableWide {
		t.Error("the table was narrowed to the cap")
	}
	// No cap, or a terminal narrower than the cap: the full width.
	if got := render(long, 120, 0); len(got) != 2 || term.Width(got[0]) <= 40 {
		t.Errorf("no cap: %q", got)
	}
	if a, b := render(long, 50, 80), render(long, 50, 0); strings.Join(a, "\n") != strings.Join(b, "\n") {
		t.Errorf("a cap wider than the terminal changes nothing:\n%q\n%q", a, b)
	}
}
