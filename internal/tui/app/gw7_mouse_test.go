package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// D345-02 (Claude Code 2.1.345): click where the selection starts,
// Shift-click where it ends.
func TestShiftClickExtendsSelection(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks, f.m.o.CopyOnSelect = true, true, true
	f.m.o.Term.Env = term.MapEnv(map[string]string{"WAYLAND_DISPLAY": "wayland-0"})
	copied := fakeClipboard(t, true)
	longToolTurn(f)
	y := rowOf(f, "Counted to nine")
	shift := func(x, y int) {
		f.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
		f.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	}
	// A Shift-click with nothing to extend is a plain click.
	shift(2, y)
	if f.m.tr.HasSelection() {
		t.Fatalf("first Shift-click selected %q", f.m.tr.SelectedText())
	}
	// Click the start, Shift-click the end: the clicked cell is included.
	f.clock.Advance(time.Second) // not a double click
	click(f, 2, y)
	shift(8, y)
	if got := f.m.tr.SelectedText(); got != "Counted" {
		t.Fatalf("click then Shift-click: %q", got)
	}
	if len(*copied) != 1 || (*copied)[0] != "wl-copy:Counted" {
		t.Fatalf("copy on release: %q", *copied)
	}
	// Another Shift-click moves the end and keeps the start.
	shift(11, y)
	if got := f.m.tr.SelectedText(); got != "Counted to" {
		t.Fatalf("second Shift-click: %q", got)
	}
	// Before the start: from the clicked cell to the start.
	f.clock.Advance(time.Second)
	click(f, 10, y)
	shift(2, y)
	if got := f.m.tr.SelectedText(); got != "Counted" { // cells 2..9; the trailing blank is trimmed
		t.Fatalf("Shift-click before the start: %q", got)
	}
	// It extends a double-click's word, across rows too.
	f.m.tr.ClearSelection()
	p, _ := f.m.tr.PointAt(4, y)
	f.m.tr.SelectWord(p)
	shift(11, y)
	if got := f.m.tr.SelectedText(); got != "Counted to" {
		t.Fatalf("word then Shift-click: %q", got)
	}
	// A drag after the Shift-click keeps extending from the same start.
	f.send(tea.MouseClickMsg{X: 11, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	f.send(tea.MouseMotionMsg{X: 16, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	f.send(tea.MouseReleaseMsg{X: 16, Y: y, Button: tea.MouseLeft})
	if got := f.m.tr.SelectedText(); got != "Counted to nine" {
		t.Fatalf("Shift-drag: %q", got)
	}
	// From a row above: several rows.
	top := rowOf(f, "count to nine")
	f.clock.Advance(time.Second)
	click(f, 2, top)
	shift(8, y)
	if got := f.m.tr.SelectedText(); !strings.HasPrefix(got, "count to nine") || !strings.HasSuffix(got, "Counted") || !strings.Contains(got, "\n") {
		t.Fatalf("Shift-click across rows: %q", got)
	}
}
