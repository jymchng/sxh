package statusline

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// OWN-101: Claude Code's auto-updater line on the notifications row,
// beside the context warning and under a toast.
func TestUpdaterNotice(t *testing.T) {
	cases := map[string]string{
		AutoUpdaterInstalled: "✔ Update installed · Restart to update",
		AutoUpdaterFailed:    "✘ Auto-update failed · Run sxh doctor",
		AutoUpdaterChecking:  "Checking for updates…",
		"":                   "",
	}
	for state, want := range cases {
		c := ctx(sessionWith(nil))
		c.Glyphs = term.Unicode
		c.Value = value(map[string]string{ValAutoUpdater: state})
		if got := term.StripANSI(noteRow(c, 120)); got != want {
			t.Errorf("%q: %q, want %q", state, got, want)
		}
	}
	s := sessionWith(nil)
	s.SetExt(ExtContextPressure, ContextPressure{Level: "warn", PercentLeft: 9})
	c := ctx(s)
	c.Glyphs = term.Unicode
	c.Value = value(map[string]string{ValAutoUpdater: AutoUpdaterInstalled})
	if got, want := term.StripANSI(noteRow(c, 120)), "Context low (9% remaining) · /compact to free up space · ✔ Update installed · Restart to update"; got != want {
		t.Errorf("with the warning: %q", got)
	}
	if rows := NoticeRows(c, "esc again to clear", 120); len(rows) != 1 || term.StripANSI(rows[0]) != right("esc again to clear", 120) {
		t.Errorf("under a toast: %q", rows)
	}
}
