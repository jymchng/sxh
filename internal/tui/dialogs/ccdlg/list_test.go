package ccdlg

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// D347-42: /memory's file list at the widths Claude Code 2.1.351 was
// captured at (docs/cc-parity/captures/cc-2.1.351/probe-tui): a label
// wider than the name column keeps its words and its facts go below it.
func TestListNarrowPutsFactsBelow(t *testing.T) {
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	items := []Item{
		{Label: "User instructions", Meta: []string{"Saved in ~/.claude/CLAUDE.md"}},
		{Label: "Project instructions", Meta: []string{"Saved in ./CLAUDE.md"}},
		{Label: "Open auto-memory folder"},
	}
	for _, c := range []struct {
		w    int
		want []string
	}{
		{100, []string{
			"  ❯ User instructions      Saved in ~/.claude/CLAUDE.md",
			"    Project instructions   Saved in ./CLAUDE.md",
			"    Open auto-memory folder"}},
		{50, []string{
			"  ❯ User instructions      Saved in ~/.claude/C…",
			"    Project instructions   Saved in ./CLAUDE.md",
			"    Open auto-memory folder"}},
		{45, []string{
			"  ❯ User instructions   Saved in ~/.claude…",
			"    Project instructions",
			"    Saved in ./CLAUDE.md",
			"    Open auto-memory folder"}},
		{42, []string{
			"  ❯ User instructions   Saved in ~/.cla…",
			"    Project instructions",
			"    Saved in ./CLAUDE.md",
			"    Open auto-memory folder"}},
		{41, []string{
			"  ❯ User instructions",
			"    Saved in ~/.claude/CLAUDE.md",
			"    Project instructions",
			"    Saved in ./CLAUDE.md",
			"    Open auto-memory folder"}},
		{30, []string{
			"  ❯ User instructions",
			"    Saved in ~/.claude/CLAU…",
			"    Project instructions",
			"    Saved in ./CLAUDE.md",
			"    Open auto-memory folder"}},
	} {
		var got []string
		for _, l := range List(env, items, ListCursor{Focused: true}, c.w, 2) {
			got = append(got, strings.TrimRight(term.StripANSI(l), " "))
		}
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%d columns:\n%s\nwant\n%s", c.w, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
}
