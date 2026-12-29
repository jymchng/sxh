package composer

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TestSlashMenuMatchedLetters: the letters that match the typed text are
// bold in the suggestion colour on the row under the cursor and bold in
// the text colour on the other rows, whose remaining letters are grey
// (Claude Code 2.1.358, live with `/co`).
func TestSlashMenuMatchedLetters(t *testing.T) {
	th := theme.Default()
	m := New(Options{Theme: th})
	boldText := th.Spec(theme.Text).Merge(theme.Spec{Bold: true}).Render("co")
	boldGrey := th.Spec(theme.Subtle).Merge(theme.Spec{Bold: true}).Render("co")
	boldSel := th.Spec(theme.Suggestion).Merge(theme.Spec{Bold: true}).Render("co")
	if boldText == boldGrey || boldText == boldSel {
		t.Fatal("the theme's colours do not differ")
	}
	if got := m.highlight("/config", "co", false, theme.Subtle); !strings.Contains(got, boldText) || strings.Contains(got, boldGrey) ||
		!strings.Contains(got, th.Render(theme.Subtle, "nfig")) {
		t.Fatalf("a row not under the cursor: %q", got)
	}
	if got := m.highlight("/copy", "co", false, theme.Suggestion); !strings.Contains(got, boldSel) {
		t.Fatalf("the row under the cursor: %q", got)
	}
}
