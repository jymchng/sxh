package prefs

import (
	"context"
	"errors"
	"testing"
)

// D353-104: the system's Reduce Motion setting is read on macOS only,
// with `defaults read com.apple.Accessibility ReduceMotionEnabled`, and
// prefersReducedMotion, when set, wins over it either way.
func TestSystemReducedMotion(t *testing.T) {
	old := systemMotion
	t.Cleanup(func() { systemMotion = old })
	set := func(goos, out string, err error) *int {
		calls := 0
		systemMotion.goos = goos
		systemMotion.read = func(context.Context) (string, error) { calls++; return out, err }
		return &calls
	}
	for _, c := range []struct {
		goos, out string
		err       error
		want      bool
		reads     int
	}{
		{"darwin", "1\n", nil, true, 1},
		{"darwin", "0\n", nil, false, 1},
		{"darwin", "", errors.New("The domain/default pair of (com.apple.Accessibility, ReduceMotionEnabled) does not exist"), false, 1},
		{"linux", "1\n", nil, false, 0},
		{"windows", "1\n", nil, false, 0},
	} {
		calls := set(c.goos, c.out, c.err)
		if got := readSystemReducedMotion(); got != c.want || *calls != c.reads {
			t.Errorf("%s %q %v: %v after %d reads, want %v after %d", c.goos, c.out, c.err, got, *calls, c.want, c.reads)
		}
	}
}

func TestReducedMotionOnFollowsSettingThenSystem(t *testing.T) {
	oldOn := systemMotionOn
	systemMotionOnce.Do(func() {})
	t.Cleanup(func() { systemMotionOn = oldOn })
	unset := FromGlobal(nil)
	for _, c := range []struct {
		name   string
		system bool
		v      *Values
		want   bool
	}{
		{"unset, system off", false, unset, false},
		{"unset, system on", true, unset, true},
		{"set false brings motion back", true, unset.With(ReducedMotion, false), false},
		{"set true, system off", false, unset.With(ReducedMotion, true), true},
		{"no values", true, nil, true},
	} {
		systemMotionOn = c.system
		if got := c.v.ReducedMotionOn(); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
