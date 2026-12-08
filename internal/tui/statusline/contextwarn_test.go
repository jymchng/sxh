package statusline

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// COMPACT-04: Claude Code's token warning (Tte) on the notifications row.
func TestContextWarning(t *testing.T) {
	cases := []struct {
		p    ContextPressure
		want string
	}{
		{ContextPressure{Level: "ok", PercentLeft: 40, AutoCompact: true, Enforced: true}, ""},
		{ContextPressure{Level: "warn", PercentLeft: 7, AutoCompact: true, Enforced: true}, "7% until auto-compact"},
		{ContextPressure{Level: "compact", PercentLeft: 0, AutoCompact: true, Enforced: true}, "auto-compact next"},
		{ContextPressure{Level: "warn", PercentLeft: 5, AutoCompact: true, EffectiveWindow: 180000, Tokens: 153000}, "85% context used"},
		{ContextPressure{Level: "warn", PercentLeft: 9}, "Context low (9% remaining) · /compact to free up space"},
		{ContextPressure{Level: "blocked", PercentLeft: 0, CompactDisabled: true}, "Context low (0% remaining)"},
	}
	for _, c := range cases {
		s := sessionWith(nil)
		s.SetExt(ExtContextPressure, c.p)
		if got := term.StripANSI(noteRow(ctx(s), 120)); got != c.want {
			t.Errorf("%+v: %q, want %q", c.p, got, c.want)
		}
	}
	// A toast shows over it.
	s := sessionWith(nil)
	s.SetExt(ExtContextPressure, cases[1].p)
	if rows := NoticeRows(ctx(s), "esc again to clear", 120); len(rows) != 1 || term.StripANSI(rows[0]) != right("esc again to clear", 120) {
		t.Fatalf("with a toast: %q", rows)
	}
}
