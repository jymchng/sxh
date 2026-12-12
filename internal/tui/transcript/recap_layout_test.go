package transcript

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TestRecapLineAtColumnZero: the away-summary recap is not indented. "※
// recap:" starts at column 0 and wrapped lines continue under column 2,
// as Claude Code 2.1.339 draws it (captured live at 80 columns).
func TestRecapLineAtColumnZero(t *testing.T) {
	c := RenderCtx{W: 80, O: opts().withDefaults()}
	txt := "You asked for a greeting and I answered with a short hello; the next step is to decide whether the parity work on the recap line needs another capture of the long wrapped text so that its continuation rows can be compared. (turn off recaps in /config)"
	var got []string
	for _, l := range recapLine(txt, c) {
		got = append(got, strings.TrimRight(ansi.Strip(l), " "))
	}
	want := []string{
		"※ recap: You asked for a greeting and I answered with a short hello; the next",
		"  step is to decide whether the parity work on the recap line needs another",
		"  capture of the long wrapped text so that its continuation rows can be",
		"  compared. (turn off recaps in /config)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("recap layout:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// OWN-014 P6: maxProseWidth also caps the recap row and the thinking
// text of the detailed view, as Claude Code 2.1.341 does (capture
// cc-2.1.341/prose-cap: with maxProseWidth 60 at 100 columns the text
// beside "∴" is 60 cells wide).
func TestMaxProseWidthCapsRecapAndThinking(t *testing.T) {
	o := opts().withDefaults()
	o.MaxProseWidth = 60
	c := RenderCtx{W: 100, O: o}
	var got []string
	for _, l := range recapLine("You asked for a greeting and I answered with a short hello; the next step is to decide whether the parity work needs another capture.", c) {
		got = append(got, strings.TrimRight(ansi.Strip(l), " "))
	}
	want := []string{
		"※ recap: You asked for a greeting and I answered with a short",
		"  hello; the next step is to decide whether the parity work",
		"  needs another capture.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("capped recap:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	think := strings.TrimSpace(strings.Repeat("Let me think about this carefully, with enough words to wrap past sixty columns for sure. ", 3))
	rows := thinkingRows(think, c)
	got = got[:0]
	for _, l := range rows {
		got = append(got, strings.TrimRight(ansi.Strip(l), " "))
	}
	want = []string{
		"∴ Let me think about this carefully, with enough words to wrap",
		"  past sixty columns for sure. Let me think about this",
		"  carefully, with enough words to wrap past sixty columns for",
		"  sure. Let me think about this carefully, with enough words",
		"  to wrap past sixty columns for sure.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("capped thinking:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The mark has the dim colour and the text is faint, not italic.
	if !strings.HasPrefix(rows[0], o.Theme.Render(theme.Subtle, "∴")+" \x1b[2m") {
		t.Fatalf("thinking style: %q", rows[0])
	}
	// Without the setting both use the full width; the thinking text is
	// Markdown (a list keeps its rows).
	c.O.MaxProseWidth = 0
	if l := ansi.Strip(thinkingRows(think, c)[0]); len(l) < 90 {
		t.Fatalf("uncapped thinking row is %d cells: %q", len(l), l)
	}
	list := thinkingRows("Steps:\n\n- one\n- two", c)
	if len(list) != 4 || ansi.Strip(list[2]) != "  - one" || list[1] != "" {
		t.Fatalf("thinking Markdown: %q", list)
	}
	if thinkingRows("  ", c) != nil {
		t.Fatal("empty thinking draws rows")
	}
}
