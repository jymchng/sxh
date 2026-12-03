package tui

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// The double-press window is Claude Code's 800 ms (binary: `MRo=800` in
// the double-press helper), measured with real key timing from the
// moment the first key is written: a second Esc 600 ms after the first
// clears the draft, and the hint is still visible 450 ms in
// (side-by-side 2026-12-03 §3 B6).
//
// The side-by-side run measured shorter windows; an instrumented run
// showed the TUI keeping the hint and the window for 800 ms after the
// key arrived, and the loss was in the driver (tmux send-keys and
// capture-pane on a machine at load 60+: one capture took longer than
// the hint lives). So the test skips when reading the screen is too
// slow to see an 800 ms hint.
func TestDoublePressWindowRealTiming(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	term.Type("draft-to-clear")
	term.WaitFor("draft-to-clear")
	for i := 0; i < 3; i++ {
		t0 := time.Now()
		term.Screen()
		if lat := time.Since(t0); lat > 100*time.Millisecond {
			t.Skipf("reading the screen took %v; too slow to see an 800 ms hint", lat)
		}
	}

	// A second press after the window does not clear (load only makes
	// the gap longer, so this half always runs).
	term.Send(harness.KeyEsc)
	term.WaitFor("esc again to clear")
	term.WaitGone("esc again to clear")
	time.Sleep(100 * time.Millisecond)
	term.Send(harness.KeyEsc)
	if s := term.WaitFor("esc again to clear"); !s.Contains("draft-to-clear") {
		t.Fatalf("a late second Esc cleared the draft:\n%s", s.Framed())
	}
	term.WaitGone("esc again to clear")

	// Within the window, timed from the first key.
	t0 := time.Now()
	term.Send(harness.KeyEsc)
	term.WaitFor("esc again to clear")
	if lat := time.Since(t0); lat > 250*time.Millisecond {
		t.Skipf("the terminal took %v to show the hint; too slow to time an 800 ms window", lat)
	}
	time.Sleep(time.Until(t0.Add(450 * time.Millisecond)))
	s := term.Screen()
	if time.Since(t0) > 600*time.Millisecond {
		t.Skipf("the screen read took until %v; too slow to time an 800 ms window", time.Since(t0))
	}
	if !s.Contains("esc again to clear") {
		t.Fatalf("the hint is gone 450 ms after Esc:\n%s", s.Framed())
	}
	time.Sleep(time.Until(t0.Add(600 * time.Millisecond)))
	term.Send(harness.KeyEsc)
	term.WaitGone("draft-to-clear")
}
