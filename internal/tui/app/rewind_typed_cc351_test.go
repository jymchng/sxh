package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/dialogs/rewind"
)

// D349-14 (Claude Code 2.1.349): text typed while the rewind menu is
// open closes the menu and goes into the prompt; "j" and "k" are text
// too, and the arrows still move the selection.
func TestRewindMenuTypedTextGoesToPrompt(t *testing.T) {
	f := rewindFixture(t)
	f.command("/rewind")
	if f.topID() != rewind.ID {
		t.Fatalf("top %q", f.topID())
	}
	f.key("up")
	if f.topID() != rewind.ID {
		t.Fatal("an arrow closed the menu")
	}
	f.typeText("jk")
	if f.topID() != "" {
		t.Fatalf("typed text left %q open", f.topID())
	}
	if got := f.m.comp.Value(); got != "jk" {
		t.Fatalf("composer %q", got)
	}
}
