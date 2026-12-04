package app

import "testing"

// Claude Code hides the composer cursor while Down has moved the focus to
// the footer (the background-tasks pill, then the agent rows) and shows
// it again when Up returns to the composer.
func TestFooterFocusHidesComposerCursor(t *testing.T) {
	f := tui5Fixture(t)
	backgroundShell(f)
	if _, cur := f.m.Render(f.m.w, f.m.h); cur == nil {
		t.Fatal("composer focused: no cursor")
	}
	f.key("down")
	if f.m.focus() == nil {
		t.Fatal("down did not focus the footer")
	}
	if _, cur := f.m.Render(f.m.w, f.m.h); cur != nil {
		t.Fatalf("footer focused: cursor still shown at %v", *cur)
	}
	f.key("up")
	if f.m.focus() != nil {
		t.Fatalf("up did not return to the composer: %+v", f.m.focus())
	}
	if _, cur := f.m.Render(f.m.w, f.m.h); cur == nil {
		t.Fatal("back in the composer: no cursor")
	}
}
