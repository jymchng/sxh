package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// modsFixture starts a daemon that loads the named sample mods of
// docs/mods/samples as --plugin-dir mods (SXH_PLUGIN_DIRS). It skips on
// a daemon without mods.
func modsFixture(t *testing.T, samples ...string) *fixture {
	t.Helper()
	dir := t.TempDir()
	var dirs []string
	for _, s := range samples {
		src := filepath.Join("..", "..", "docs", "mods", "samples", s)
		dst := filepath.Join(dir, s)
		if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dst)
	}
	f := newFixture(t, harness.DaemonOptions{
		Rules: []harness.Rule{harness.Ask("Bash")},
		Env:   []string{"SXH_PLUGIN_DIRS=" + strings.Join(dirs, string(os.PathListSeparator))},
	})
	caps := f.do("runtime.capabilities", map[string]any{})
	feats, _ := caps["features"].([]any)
	has := map[string]bool{}
	for _, x := range feats {
		if s, ok := x.(string); ok {
			has[s] = true
		}
	}
	if !has["mods"] || !has["mods_render"] {
		t.Skip("this sxh-daemon has no mods (features mods, mods_render)")
	}
	return f
}

// MOD-101, MOD-102, MOD-103: the hello sample's toast and status line, and
// the turn-band sample's band after a turn; ctrl+x tab focuses its
// Button and Enter hides the band (Claude Code 2.1.339 captures 04, 06,
// 13, 20).
func TestModsSamplesToastStatusBand(t *testing.T) {
	f := modsFixture(t, "hello", "turn-band")
	term := f.start(normal)
	term.WaitFor(harness.All("⚠ hello: hello status"))
	term.Checkpoint("mods-status")

	submit(term, "e2e hello")
	term.WaitFlat("scripted fake provider.")
	s := term.WaitFor(harness.All("Last turn:", "tool calls", "[ Hide ]", "[-]"))
	if !s.Contains("That turn took") {
		t.Logf("the turn toast was gone already:\n%s", s.Framed())
	}
	term.Checkpoint("mods-band")

	term.Send(harness.Ctrl('x'))
	term.Send(harness.KeyTab)
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All(harness.Not("Last turn:"), "⚠ hello: hello status"))
	term.Checkpoint("mods-band-hidden")
}
