package prefs

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// D353-104, D354-137: the system's setting is `defaults read
// com.apple.Accessibility ReduceMotionEnabled` on macOS and GNOME's on
// Linux, where the older key counts only when the newer cannot be read.
func TestSystemReducedMotion(t *testing.T) {
	old := systemMotion
	t.Cleanup(func() { systemMotion = old })
	const (
		mac = "/usr/bin/defaults read com.apple.Accessibility ReduceMotionEnabled"
		a11 = "/usr/bin/gsettings get org.gnome.desktop.a11y.interface reduced-motion"
		ani = "/usr/bin/gsettings get org.gnome.desktop.interface enable-animations"
	)
	for _, c := range []struct {
		goos  string
		out   map[string]string // a command that is not here fails
		want  bool
		reads string
	}{
		{"darwin", map[string]string{mac: "1\n"}, true, mac},
		{"darwin", map[string]string{mac: "0\n"}, false, mac},
		{"darwin", nil, false, mac},
		{"linux", map[string]string{ani: "true\n"}, false, a11 + "|" + ani},
		{"linux", map[string]string{ani: "false\n"}, true, a11 + "|" + ani},
		{"linux", map[string]string{a11: "'reduce'\n"}, true, a11},
		{"linux", map[string]string{a11: "'no-preference'\n", ani: "false\n"}, false, a11},
		{"linux", nil, false, a11 + "|" + ani},
		{"windows", map[string]string{mac: "1\n", ani: "false\n"}, false, ""},
	} {
		var calls []string
		systemMotion.goos = c.goos
		systemMotion.read = func(_ context.Context, argv ...string) (string, error) {
			cmd := strings.Join(argv, " ")
			calls = append(calls, cmd)
			if out, ok := c.out[cmd]; ok {
				return out, nil
			}
			return "", errors.New("no such key")
		}
		if got := readSystemReducedMotion(); got != c.want || strings.Join(calls, "|") != c.reads {
			t.Errorf("%s %q: %v after %q, want %v after %q", c.goos, c.out, got, calls, c.want, c.reads)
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
