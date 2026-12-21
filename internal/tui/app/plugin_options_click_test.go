package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// D352-44 (Claude Code 2.1.352: "mouse clicks did not move the cursor
// in a plugin's input field"), in a terminal with mouse clicks on: a
// click on an option's row focuses it, and in a text field puts the
// cursor on the clicked character (past the text: its end); another
// option's row takes the focus.
func TestPluginOptionFieldClickWithMouse(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptPluginOptions), append([]string{"plugins", "plugin_options", "extensions_reload"}, recFeatures...)...)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/plugin configure optp")
	f.key("down") // Region
	f.typeText("eu-west")
	lines, _ := f.m.Render(100, 40)
	row, col := -1, -1
	for i, l := range lines {
		if p := term.StripANSI(l); strings.Contains(p, "Region") && strings.Contains(p, "eu-west") {
			row, col = i, term.Width(p[:strings.Index(p, "eu-west")])
		}
	}
	if row < 0 {
		t.Fatalf("no Region row:\n%s", f.screen())
	}
	f.key("up") // the focus leaves the row; the click brings it back
	f.send(tea.MouseClickMsg{X: col + 2, Y: row, Button: tea.MouseLeft})
	f.typeText("X")
	f.mustContain("euX-west")
	f.send(tea.MouseClickMsg{X: col + 40, Y: row, Button: tea.MouseLeft})
	f.typeText("Z")
	f.mustContain("euX-westZ")
	f.send(tea.MouseClickMsg{X: col, Y: row + 2, Button: tea.MouseLeft})
	f.mustContain("◀ false ▶")
}
