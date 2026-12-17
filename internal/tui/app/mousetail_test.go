package app

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// D348-23 (Claude Code 2.1.348; 2.1.351 live, probe-tui): the pieces of
// a mouse report split on a slow link are not typed into the prompt, in
// both forms the input reader gives them (an unknown sequence then keys;
// Alt+[ then keys), while other text, typed digits and a real Alt+[
// still arrive.
func TestSplitMouseReportIsDropped(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("ab")
	f.send(uv.UnknownEvent("\x1b[<35;61;"))
	f.typeText("29M")
	if got := f.m.comp.Value(); got != "ab" {
		t.Fatalf("unknown start: prompt %q", got)
	}
	f.send(tea.KeyPressMsg{Code: '[', Mod: tea.ModAlt})
	f.typeText("<35;61;29m")
	if got := f.m.comp.Value(); got != "ab" {
		t.Fatalf("alt+[ start: prompt %q", got)
	}
	// Cut right after its escape: Esc, then the rest as keys.
	f.send(tea.KeyPressMsg{Code: tea.KeyEscape})
	f.typeText("[<35;61;29M")
	if got := f.m.comp.Value(); got != "ab" {
		t.Fatalf("esc start: prompt %q", got)
	}
	// "[" typed after Esc is text when no "<" follows.
	f.clock.Advance(2 * time.Second) // not a double Esc
	f.send(tea.KeyPressMsg{Code: tea.KeyEscape})
	f.typeText("[x")
	if got := f.m.comp.Value(); got != "ab[x" {
		t.Fatalf("esc then [x: prompt %q", got)
	}
	f.key("backspace")
	f.key("backspace")
	// The report ends at a key that cannot be part of it.
	f.send(uv.UnknownEvent("\x1b[<35;6"))
	f.typeText("1x")
	if got := f.m.comp.Value(); got != "abx" {
		t.Fatalf("ended by x: prompt %q", got)
	}
	// Typed digits are text; so are digits long after a start.
	f.typeText("1;2M")
	f.send(uv.UnknownEvent("\x1b[<35;"))
	f.clock.Advance(4 * time.Second)
	f.typeText("7")
	if got := f.m.comp.Value(); got != "abx1;2M7" {
		t.Fatalf("typed digits: prompt %q", got)
	}
}
