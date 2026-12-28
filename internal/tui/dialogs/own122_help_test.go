package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code 2.1.358, live (OWN-122): under 88 columns the shortcuts
// keep their three columns, which shrink in proportion; an entry wraps
// in its column. At 80 columns the columns are 22, 31 and 23 cells
// (this environment has no "! for shell mode" row).
func TestShortcutColumnsShrink(t *testing.T) {
	e := env(state.New())
	for _, c := range []struct {
		w    int
		rows []string
	}{
		{80, []string{"  / for commands        esc twice to clear input       ctrl+shift+_ to undo"}},
		{70, []string{"  / for commands     esc twice to clear input   ctrl+shift+_ to undo"}},
		{60, []string{"  / for commands  esc twice to clear     ctrl+shift+_ to", "  shift+← to      input                  undo"}},
		{120, []string{"  / for commands          esc twice to clear input           ctrl+shift+_ to undo"}},
	} {
		rows := Shortcuts{}.View(e, c.w, 30)
		checkWidth(t, rows, c.w)
		got := plain(rows)
		for _, want := range c.rows {
			if !strings.Contains(got, want) {
				t.Errorf("at %d columns, no row %q in:\n%s", c.w, want, got)
			}
		}
	}
}
