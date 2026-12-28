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

// Claude Code 2.1.358, live (OWN-122): the Ask tab of a new project lists
// no rule; sxh-daemon's three shipped rules are not listed there.
func TestAskTabLeavesOutTheShippedRules(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	e := env(s, "permission_rules")
	d := NewPermissions(PermissionsOptions{CanEdit: true})
	d.SetRules(RulesList{Mode: "default", Rules: []Rule{
		{ID: "config:0", Source: "config", ToolPattern: "Bash", Effect: "ask"},
		{ID: "config:1", Source: "config", ToolPattern: "*", Effect: "ask", ToolEffects: []string{"write"}},
		{ID: "config:2", Source: "config", ToolPattern: "*", Effect: "ask", ToolEffects: []string{"network"}},
		{ID: "config:3", Source: "config", ToolPattern: "WebFetch", Effect: "ask"},
	}}, 0)
	act(t, e, d, key("right")) // Allow → Ask
	got := plain(d.View(e, 100, 30))
	if strings.Contains(got, "Bash") || strings.Contains(got, "tools]") || !strings.Contains(got, "WebFetch") {
		t.Fatalf("Ask tab:\n%s", got)
	}
}

// Claude Code 2.1.358, live (OWN-122): in a terminal that sends
// Shift+Enter by itself (Ghostty, Kitty, iTerm2, WezTerm, Warp) the
// shortcuts say `shift+enter to add a line`; elsewhere `backslash (\)
// then enter to add a line`. sxh always said the second.
func TestShortcutsNameShiftEnterInANativeTerminal(t *testing.T) {
	e := env(state.New())
	if got := plain(Shortcuts{}.View(e, 120, 30)); !strings.Contains(got, `backslash (\) then enter to add a`) || strings.Contains(got, "shift+enter") {
		t.Errorf("another terminal:\n%s", got)
	}
	e.ShiftEnter = true
	if got := plain(Shortcuts{}.View(e, 120, 30)); !strings.Contains(got, "  shift+enter to add a line  ") || strings.Contains(got, "backslash") {
		t.Errorf("a terminal with Shift+Enter:\n%s", got)
	}
	if got := strings.Join(ShortcutEntries(e), "\n"); !strings.Contains(got, "shift+enter to add a line") || strings.Contains(got, "backslash") {
		t.Errorf("/help's list:\n%s", got)
	}
}
