package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// D353-104 (Claude Code 2.1.353): unset, the /config "Reduce motion"
// row shows the system's Reduce Motion (macOS), and turning it off
// there writes false, which brings the animations back.
func TestConfigReduceMotionFollowsSystem(t *testing.T) {
	old := systemReducedMotion
	t.Cleanup(func() { systemReducedMotion = old })
	f := plainCfg(t)
	for _, system := range []bool{false, true} {
		systemReducedMotion = func() bool { return system }
		r, ok := findRow("reduceMotion")
		if !ok {
			t.Fatal("no Reduce motion row")
		}
		want := "off"
		if system {
			want = "on"
		}
		if got := f.m.rowValue(r); got != want {
			t.Errorf("system %v: row %q, want %q", system, got, want)
		}
	}
	f.m.prefs = f.m.prefs.With(prefs.ReducedMotion, false)
	r, _ := findRow("reduceMotion")
	if got := f.m.rowValue(r); got != "off" {
		t.Errorf("set false on a system with Reduce Motion: %q", got)
	}
}
