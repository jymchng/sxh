package transcript

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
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
