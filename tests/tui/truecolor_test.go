package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// On a terminal Claude Code draws 24-bit colour on (COLORTERM=truecolor)
// the themes are their RGB tables; elsewhere the 256-colour tables, as
// before (OWN-122). Inside tmux both programs keep to 256 colours unless
// CLAUDE_CODE_TMUX_TRUECOLOR is set, so the 24-bit half runs on the pty
// backend.
func TestTrueColorTheme(t *testing.T) {
	for _, c := range []struct {
		name string
		env  []string
		want string // the prompt's rule
		not  string
	}{
		{"256", []string{"TERM=xterm-256color", "COLORTERM="}, "38;5;244", "38;2;"},
		{"truecolor", []string{"TERM=xterm-256color", "COLORTERM=truecolor"}, "38;2;136;136;136", "38;5;244"},
		{"no-color-wins", []string{"TERM=xterm-256color", "COLORTERM=truecolor", "NO_COLOR=1"}, "", "38;"},
		// FORCE_COLOR is a floor, used where nothing else decides: this
		// TERM decides 256. It keeps colour against NO_COLOR.
		{"force-color-against-no-color", []string{"TERM=xterm-256color", "COLORTERM=", "FORCE_COLOR=3", "NO_COLOR=1"}, "38;5;244", "38;2;"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			writeTUIConfig(t, f.home)
			term := harness.Open(t, harness.Options{
				Command: harness.Command{
					Path: harness.TUIBinary(t),
					Args: tuiArgs(f.d),
					Env:  harness.MergeEnv(tuiEnv(f.d, f.home), c.env),
					Dir:  f.workspace,
				},
				Cols: classic.cols, Rows: classic.rows,
			})
			f.ready(term)
			if term.Backend() == harness.BackendTmux && c.name != "256" {
				t.Skip("inside tmux the colour level is 256 (Claude Code's rule); the pty backend covers this")
			}
			screen := term.Terminal().ScreenANSI()
			var rule string
			for _, l := range strings.Split(screen, "\n") {
				if strings.Contains(l, "────────") {
					rule = l
					break
				}
			}
			if rule == "" {
				t.Skipf("backend %s gives no styled screen", term.Backend())
			}
			if c.want != "" && !hasSGR(rule, c.want) {
				t.Errorf("the prompt's rule lacks SGR %s: %q", c.want, rule)
			}
			if strings.Contains(strings.ReplaceAll(screen, ":", ";"), c.not) {
				t.Errorf("the screen has SGR %s:\n%q", c.not, screen)
			}
		})
	}
}
