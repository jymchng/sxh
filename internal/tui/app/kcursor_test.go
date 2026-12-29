package app

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// kcursorFixture is a session with one reply holding a link.
func kcursorFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, daemonlink.RoleController)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 24})
	f.userPrompt("u1", "t1", 1, "hi")
	ev := f.ev("message.created", map[string]any{"item_id": "a1", "type": state.ItemAssistant})
	ev.Item = item("a1", "t1", state.ItemAssistant, 2, map[string]any{"text": "See https://example.com/docs for details."})
	f.emit(ev)
	f.completeTurn("t1")
	_ = f.screen() // a frame is drawn before any key
	return f
}

// cursorRow is the plain text of the rendered row that holds the
// reverse-video cursor cell, and the cell's text.
func (f *fixture) cursorRow() (string, string, bool) {
	lines, _ := f.m.Render(f.m.w, f.m.h)
	for _, l := range lines[:len(lines)-6] { // the transcript, above the prompt
		if i := strings.Index(l, "\x1b[7m"); i >= 0 {
			rest := l[i+len("\x1b[7m"):]
			cell := rest[:strings.Index(rest, "\x1b[")]
			return l, cell, true
		}
	}
	return "", "", false
}

// D348-02 (Claude Code 2.1.351, live captures cc-2.1.351/tui/sel-*):
// Shift+Left at an empty prompt shows the cursor on the last character in
// view with the keys row; arrows move it; Shift+arrows select; Ctrl+C
// copies and leaves.
func TestKeyCursorSelectAndCopy(t *testing.T) {
	f := kcursorFixture(t)
	f.key("shift+left")
	if !f.m.kcursorOn() {
		t.Fatal("shift+left at an empty prompt did not show the cursor")
	}
	if got := f.toastText(); got != "↑/↓ to move · shift+← to select · backspace to cancel · ctrl+] to open links" {
		t.Fatalf("keys row %q", got)
	}
	if _, cell, ok := f.cursorRow(); !ok || cell == "" {
		t.Fatalf("no cursor cell drawn:\n%s", f.screen())
	}
	f.key("shift+left")
	if !f.m.tr.KeySelecting() || f.toastText() != "ctrl+c to copy · backspace to cancel" {
		t.Fatalf("selecting %v, row %q", f.m.tr.KeySelecting(), f.toastText())
	}
	if got := f.m.tr.SelectedText(); len([]rune(got)) != 2 {
		t.Fatalf("Shift+Left from the cursor selects two cells, got %q", got)
	}
	f.key("ctrl+c")
	if f.m.kcursorOn() || f.m.quiting {
		t.Fatalf("ctrl+c: cursor %v quitting %v", f.m.kcursorOn(), f.m.quiting)
	}
	if !strings.Contains(f.toastText(), "2 chars") {
		t.Fatalf("copy notice %q", f.toastText())
	}
}

// The copy notice of a slow clipboard does not take the keys row of a
// cursor started since.
func TestKeyCursorKeepsItsRowWhenACopyEndsLate(t *testing.T) {
	f := kcursorFixture(t)
	f.key("shift+left")
	row := f.toastText()
	f.m.copied(copiedMsg{text: "ab", method: term.CopyNativeTool})
	if got := f.toastText(); got != row {
		t.Fatalf("the late copy notice replaced the keys row: %q", got)
	}
}

// Backspace and Esc leave; a typed character leaves and goes into the
// prompt; with text in the prompt Shift+Left is the prompt's.
func TestKeyCursorLeaves(t *testing.T) {
	f := kcursorFixture(t)
	for _, k := range []string{"backspace", "esc"} {
		f.key("shift+left")
		f.key(k)
		if f.m.kcursorOn() {
			t.Fatalf("%s did not leave", k)
		}
	}
	f.key("shift+left")
	f.typeText("x")
	if f.m.kcursorOn() || f.m.comp.Value() != "x" {
		t.Fatalf("typed x: cursor %v prompt %q", f.m.kcursorOn(), f.m.comp.Value())
	}
	f.key("shift+left")
	if f.m.kcursorOn() {
		t.Fatal("shift+left with text in the prompt showed the cursor")
	}
}

// Ctrl+] opens the link under the cursor; when the browser does not open,
// Claude Code's notice names the address. On a cell with no link it only
// leaves.
func TestKeyCursorOpenLink(t *testing.T) {
	var opened []string
	defer func(o func(string) error) { openLink = o }(openLink)
	openLink = func(u string) error { opened = append(opened, u); return errors.New("no browser") }
	f := kcursorFixture(t)
	f.key("shift+left")
	f.key("ctrl+]") // the last cell: no link
	_ = f.screen()
	if f.m.kcursorOn() || len(opened) != 0 {
		t.Fatalf("no link: cursor %v opened %v", f.m.kcursorOn(), opened)
	}
	f.key("shift+left")
	// Walk to the reply's row, then onto the address.
	for i := 0; i < 8 && !strings.Contains(cursorLine(f), "https://example.com/docs"); i++ {
		f.key("up")
	}
	line, col, _ := f.m.tr.KeyCursorText()
	at := strings.Index(line, "https://")
	if at < 0 {
		t.Fatalf("cursor never reached the reply: %q\n%s", line, f.screen())
	}
	for col > at+3 {
		f.key("left")
		_, col, _ = f.m.tr.KeyCursorText()
	}
	for col < at+3 {
		f.key("right")
		_, col, _ = f.m.tr.KeyCursorText()
	}
	f.key("ctrl+]")
	if len(opened) != 1 || opened[0] != "https://example.com/docs" {
		t.Fatalf("opened %v (row %q col %d)", opened, line, col)
	}
	f.mustContain("∷ Couldn't open your browser. Open https://example.com/docs yourself.")
}

func cursorLine(f *fixture) string {
	l, _, _ := f.m.tr.KeyCursorText()
	return l
}
