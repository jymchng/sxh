package dialogs

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// The row of the first Ctrl+C follows the dialog's key row (Claude Code
// 2.1.358, live: /help "close", /theme "cancel", a /hooks event "go
// back", a search field with text "close" and the dialog closes whole).
func TestAgainRowFollowsTheKeyRow(t *testing.T) {
	e := env(nil)
	for _, tc := range []struct {
		rows  []string
		word  string
		whole bool
		want  []string
	}{
		{[]string{"body", "", "  ←/→ to switch · esc to close"}, "close", false, []string{"body", "", "  ctrl+c again to close"}},
		{[]string{"body", "", " tab to amend · esc to cancel"}, "cancel", false, []string{"body", "", " ctrl+c again to cancel"}},
		{[]string{"  ↑/↓ to navigate · enter to view · esc to go back"}, "go back", false, []string{"  ctrl+c again to go back"}},
		{[]string{"  ⌕ the", "  esc to clear"}, "close", true, []string{"  ⌕ the", "  ctrl+c again to close"}},
		{[]string{"  Esc to cancel · Tab to amend"}, "cancel", false, []string{"  ctrl+c again to cancel"}},
		{[]string{"  enter to save · esc to", "  cancel"}, "cancel", false, []string{"  ctrl+c again to cancel", ""}},
		{[]string{"no key row"}, "close", false, []string{"no key row"}},
	} {
		a := AgainOf(nil, tc.rows)
		if a.Word != tc.word || a.Whole != tc.whole {
			t.Errorf("%q: word %q whole %v", tc.rows, a.Word, a.Whole)
		}
		got := AgainRows(e, nil, tc.rows, "ctrl+c")
		for i := range got {
			if ansi.Strip(got[i]) != tc.want[i] {
				t.Errorf("%q: row %d = %q, want %q", tc.rows, i, ansi.Strip(got[i]), tc.want[i])
			}
		}
	}
}
