package config

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// Claude Code 2.1.358 (live, OWN-122, Opus 5.6): `Thinking can't be
// turned off for Opus 5.6` is no row under Thinking mode: it stands
// under the list, an empty row above it, only while that setting has
// the focus, and the key row then offers no toggle. sxh drew it under
// the setting all the time.
func TestFixedSettingNoteShowsWhenFocused(t *testing.T) {
	const note = "Thinking can't be turned off for Opus 5.6"
	list := []Setting{
		{Key: "a", Label: "Reduce motion", Kind: Bool, Value: Off},
		{Key: "t", Label: "Thinking mode", Kind: Bool, Value: On, Note: note},
		{Key: "b", Label: "Session recap", Kind: Bool, Value: On},
	}
	s, e := NewSettings(list), env()
	s.HandleAction(e, keymap.SelectNext, "") // the list: Reduce motion
	if out := plain(s.Lines(e, 100, 20)); strings.Contains(out, note) {
		t.Fatalf("the note shows away from its setting:\n%s", out)
	}
	h := s.Height(e, 100)
	s.HandleAction(e, keymap.SelectNext, "") // Thinking mode
	out := plain(s.Lines(e, 100, 20))
	if !strings.HasSuffix(out, "    Session recap"+strings.Repeat(" ", 2)+"on\n\n  "+note) {
		t.Fatalf("the note stands under the list:\n%s", out)
	}
	if strings.Contains(out, "Thinking mode"+strings.Repeat(" ", 2)+"on\n    "+note) {
		t.Fatalf("the note is a row under its setting:\n%s", out)
	}
	if got := s.Height(e, 100); got != h+2 {
		t.Errorf("height %d, want %d", got, h+2)
	}
	if hint := s.Hint(false, false); strings.Contains(hint, "toggle") {
		t.Errorf("key row %q", hint)
	}
}
