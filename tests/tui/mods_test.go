package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// modsFixture starts a daemon with mods; it returns the --plugin-dir
// arguments that load the named sample mods of docs/mods/samples (as
// copies). It skips on a daemon without mods.
func modsFixture(t *testing.T, samples ...string) (*fixture, []string) {
	t.Helper()
	dir := t.TempDir()
	for _, s := range samples {
		src := filepath.Join("..", "..", "docs", "mods", "samples", s)
		dst := filepath.Join(dir, s)
		if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
			t.Fatal(err)
		}
	}
	f := newFixture(t, harness.DaemonOptions{
		Rules: []harness.Rule{harness.Ask("Bash")},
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
	// One --plugin-dir holding the samples: a folder of plugins.
	return f, []string{"--plugin-dir", dir}
}

// MOD-101, MOD-102, MOD-103: the hello sample's toast and status line, and
// the turn-band sample's band after a turn; ctrl+x tab focuses its
// Button and Enter hides the band (Claude Code 2.1.339 captures 04, 06,
// 13, 20).
func TestModsSamplesToastStatusBand(t *testing.T) {
	f, args := modsFixture(t, "hello", "turn-band")
	term := f.start(normal, args...)
	// sxh's daemon loads a session's mods at its first prompt (Claude
	// Code at session start), so the status row comes with the turn.
	submit(term, "e2e hello")
	term.WaitFlat("scripted fake provider.")
	s := term.WaitFor(harness.All("⚠ hello: hello status", "Last turn:", "tool calls", "[ Hide ]", "[-]"))
	if !s.Contains("That turn took") {
		t.Logf("the turn toast was gone already:\n%s", s.Framed())
	}
	term.Checkpoint("mods-band")

	// The band folds and unfolds with ctrl+x ctrl+a (live capture 57).
	term.Send(harness.Ctrl('x'))
	term.Send(harness.Ctrl('a'))
	term.WaitFor(harness.All("▸ plugin panel hidden · ctrl+x ctrl+a or click to show", harness.Not("Last turn:"), "⚠ hello: hello status"))
	term.Checkpoint("mods-band-folded")
	term.Send(harness.Ctrl('x'))
	term.Send(harness.Ctrl('a'))
	term.WaitFor(harness.All("Last turn:", "[-]", harness.Not("plugin panel hidden")))
	// ctrl+x tab focuses the Button; Enter presses it and the mod hides
	// its band (capture 20).
	term.Send(harness.Ctrl('x'))
	term.Send(harness.KeyTab)
	term.WaitStable()
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All(harness.Not("Last turn:"), harness.Not("plugin panel hidden"), "⚠ hello: hello status"))
}

// MOD-104, MOD-106, MOD-114: a pane a mod opens at session start
// (testdata/mods/pane-open) waits unasked at 120 columns and docks once
// the terminal is 150 wide, ✕ on its first row; ctrl+x tab focuses it
// and ctrl+x x closes it through the daemon (live captures 16, 18, 61).
// The tool-calls sample opens its pane from a command, and sxh's daemon
// has no $.command.register yet.
func TestModsSamplesPane(t *testing.T) {
	f, _ := modsFixture(t)
	dir := filepath.Join(t.TempDir(), "pane-open")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "mods", "pane-open"))); err != nil {
		t.Fatal(err)
	}
	term := f.start(normal, "--plugin-dir", dir)
	submit(term, "e2e hello")
	term.WaitFlat("scripted fake provider.")
	if s := waitIdle(term); s.Contains("Pane body from the mod.") {
		t.Fatalf("an unasked pane seated at 120 columns:\n%s", s.Framed())
	}
	term.Resize(150, 40)
	s := term.WaitFor(harness.All("Pane body from the mod.", "✕"))
	if r := s.Row("Pane body from the mod."); r < 0 || !strings.Contains(s.Lines[r], "│") {
		t.Fatalf("the pane is not docked beside the transcript:\n%s", s.Framed())
	}
	term.Checkpoint("mods-pane")
	term.Send(harness.Ctrl('x'))
	term.Send(harness.KeyTab)
	term.Send(harness.Ctrl('x'))
	term.Type("x")
	term.WaitFor(harness.Not("Pane body from the mod."))
}
