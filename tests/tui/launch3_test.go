package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// LAUNCH-16: the first start shows Claude Code's theme chooser before
// the session (captured from 2.1.339: "Let's get started.", "Choose the
// text style that looks best with your terminal", "To change this
// later, run /theme", the seven built-in themes with the highlight on
// "Auto (match terminal)", the preview and the syntax theme line). The
// choice is saved as the theme setting, and the next start goes
// straight to the prompt.
func TestFirstRunThemeChooser(t *testing.T) {
	f := newFixture(t)
	// A home nobody started sxh in: no hasCompletedOnboarding.
	if err := os.WriteFile(filepath.Join(f.home, ".sxh.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	term := f.open(normal)
	scr := term.WaitFor(harness.All("Let's get started.", "Choose the text style that looks best with your terminal",
		"To change this later, run /theme", "❯ ✔ Auto (match terminal)", "Syntax theme: "))
	for _, want := range []string{"Welcome to sxh", "Dark mode", "Light mode", "Dark mode (colorblind-friendly)", "Light mode (colorblind-friendly)",
		"Dark mode (ANSI colors only)", "Light mode (ANSI colors only)", `console.log("Hello, World!");`} {
		if !scr.Contains(want) {
			t.Errorf("the chooser lacks %q:\n%s", want, scr)
		}
	}
	if scr.Contains("New custom theme") || scr.Contains("esc to cancel") {
		t.Errorf("the first-run chooser has no custom-theme row and no hint row:\n%s", scr)
	}
	term.Checkpoint("first-run-theme")
	// Light mode: two rows down.
	term.Send(harness.KeyDown)
	term.WaitFor("❯   Dark mode")
	term.Send(harness.KeyDown)
	term.WaitFor("❯   Light mode")
	term.Send(harness.KeyEnter)
	f.ready(term)
	if scr := term.Screen(); scr.Contains("Let's get started.") {
		t.Fatalf("the chooser is still shown:\n%s", scr)
	}
	// Saved as the user's theme setting.
	c := f.d.Dial("e2e-theme")
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	var view struct {
		Settings []struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		} `json:"settings"`
	}
	if err := c.Do(ctx, "settings.get", map[string]any{}, &view); err != nil {
		t.Fatal(err)
	}
	saved := ""
	for _, s := range view.Settings {
		if s.Key == "theme" {
			saved = string(s.Value)
		}
	}
	if saved != `"light"` {
		t.Errorf("theme setting = %s, want \"light\"", saved)
	}
}

// LAUNCH-10: --safe-mode shows Claude Code's notice under the header
// (2.1.339: "⚠ Safe mode: all customizations are off (CLAUDE.md, skills,
// plugins, hooks, MCP, agents, and more)" / "Restart without --safe-mode
// to turn customizations back on"), and /theme says custom themes are
// disabled; the environment variable names itself in the notice.
func TestSafeModeNotice(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal, "--safe-mode")
	scr := term.WaitFor(harness.All("⚠ Safe mode: all customizations are off (CLAUDE.md, skills, plugins, hooks, MCP, agents, and more)",
		"Restart without --safe-mode to turn customizations back on"))
	term.Checkpoint("safe-mode")
	_ = scr
	term.Type("/theme")
	term.Send(harness.KeyEnter)
	pick := term.WaitFor(harness.All("Choose the text style that looks best with your terminal",
		"Custom themes are disabled in safe mode — restart without --safe-mode to create or edit them"))
	if pick.Contains("New custom theme") {
		t.Errorf("safe mode offers a custom theme:\n%s", pick)
	}
	term.Send(harness.KeyEsc)

	f2 := newFixture(t)
	f2.env = append(f2.env, "SXH_SAFE_MODE=1")
	term2 := f2.start(normal)
	term2.WaitFor(harness.All("⚠ Safe mode: all customizations are off", "Unset SXH_SAFE_MODE to turn customizations back on"))
}
