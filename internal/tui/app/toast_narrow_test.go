package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// toast-dropped-narrow (E2E gap): at 40x12 and 60x20 a toast is shown
// whole (wrapped onto a second notifications row when it does not fit one), the
// composer keeps its prompt row, and the frame stays exactly h rows of at
// most w cells.
func TestToastVisibleAtNarrowSizes(t *testing.T) {
	const long = "permission modes needs daemon support (permission_modes)"
	for _, sz := range [][2]int{{40, 12}, {60, 20}} {
		f := newFixture(t, daemonlink.RoleController)
		f.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		f.m.toasts.Show(long, f.m.now, 3*time.Second)
		scr := f.screen()
		f.checkFrame()
		lines := strings.Split(scr, "\n")
		var flat []string
		for _, l := range lines {
			flat = append(flat, strings.TrimSpace(l))
		}
		if !strings.Contains(strings.Join(flat, " "), long) {
			t.Fatalf("%dx%d: toast not shown whole:\n%s", sz[0], sz[1], scr)
		}
		prompt := -1
		for i, l := range lines {
			if strings.HasPrefix(l, "❯") {
				prompt = i
			}
		}
		if prompt < 0 || prompt >= len(lines)-2 {
			t.Fatalf("%dx%d: composer hidden or below the footer:\n%s", sz[0], sz[1], scr)
		}
		// The double-press exit hint replaces the footer and fits one
		// row at 40 columns.
		f.m.toasts.ShowFooter("Press Ctrl-C again to exit", f.m.now, 800*time.Millisecond)
		if scr := f.screen(); !strings.Contains(lastLine(scr), "Press Ctrl-C again to exit") {
			t.Fatalf("%dx%d: exit hint:\n%s", sz[0], sz[1], scr)
		}
		// Once the toast expires the footer is one row again.
		f.advance(4 * time.Second)
		if scr := f.screen(); strings.Contains(scr, "needs sxh-daemon") || strings.Contains(scr, "Ctrl-C again") {
			t.Fatalf("%dx%d: toast did not expire:\n%s", sz[0], sz[1], scr)
		}
	}
}
