package config

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TestValuesAreSecondaryGrey: every value of the Config list is in the
// secondary grey, under the cursor too; only the name under the cursor
// takes the suggestion colour (Claude Code 2.1.358, live: `❯` and the
// name 153, `on`, `auto (400k tokens) ›` and `‹ Auto (default) ›` 248).
func TestValuesAreSecondaryGrey(t *testing.T) {
	e := env()
	s := NewSettings([]Setting{
		{Key: "b", Label: "Show tips", Kind: Bool, Value: On},
		{Key: "m", Label: "Theme", Kind: Menu, Value: "dark", Options: []Option{{Value: "dark", Label: "Dark mode"}}},
		{Key: "e", Label: "Editor mode", Kind: Enum, Value: "normal", Options: []Option{{Value: "normal", Label: "normal"}, {Value: "vim", Label: "vim"}}},
	})
	grey := func(t string) string { return e.Theme.Render(theme.Subtle, t) }
	out := strings.Join(s.Lines(e, 100, 20), "\n")
	for _, want := range []string{grey("on"), grey("Dark mode ›"), grey("normal")} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in:\n%q", want, out)
		}
	}
	// The cursor on each row in turn.
	for _, want := range []string{grey("on"), grey("Dark mode ›"), grey("‹ normal ›")} {
		s.HandleAction(e, keymap.SelectNext, "")
		out = strings.Join(s.Lines(e, 100, 20), "\n")
		if !strings.Contains(out, want) {
			t.Fatalf("under the cursor, no %q in:\n%q", want, out)
		}
	}
	if name := e.Theme.Render(theme.Suggestion, "Editor mode"); !strings.Contains(out, name[:strings.Index(name, "Editor mode")+len("Editor mode")]) {
		t.Fatalf("the name under the cursor:\n%q", out)
	}
}
