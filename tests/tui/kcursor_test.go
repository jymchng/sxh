package tui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// D348-02 (Claude Code 2.1.348, live 2.1.351: captures
// cc-2.1.351/tui/sel-*.ansi): Shift+Left at an empty prompt shows a
// cursor in the conversation with its key row above the prompt;
// Shift+Left again selects, Ctrl+C copies and leaves.
func TestKeyboardCursorSelectsAndCopies(t *testing.T) {
	f := newFixture(t)
	bin, clip := t.TempDir(), filepath.Join(t.TempDir(), "clip")
	tool := "#!/bin/sh\ncat > '" + clip + ".tmp' && mv '" + clip + ".tmp' '" + clip + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "wl-copy"), []byte(tool), 0o755); err != nil {
		t.Fatal(err)
	}
	f.env = append(f.env, "WAYLAND_DISPLAY=wayland-e2e", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	term := f.start(classic)
	submit(term, "e2e long")
	term.WaitFlat("Long-complete-marker.")
	waitIdle(term)

	term.Send(harness.KeyShiftLeft)
	term.WaitFor(harness.All("↑/↓ to move", "shift+← to select", "backspace to cancel", "ctrl+] to open links"))
	term.Send(harness.KeyShiftLeft, harness.KeyShiftLeft)
	term.WaitFor(harness.All("ctrl+c to copy", "backspace to cancel"))
	term.Send(harness.KeyCtrlC)
	term.WaitGone("backspace to cancel")

	var text string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(clip); err == nil && len(b) > 0 {
			text = string(b)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len([]rune(text)) < 2 {
		t.Fatalf("copied %q:\n%s", text, term.Screen().Framed())
	}

	// Backspace leaves without copying; typing leaves and types.
	term.Send(harness.KeyShiftLeft)
	term.WaitFor("shift+← to select")
	term.Send(harness.KeyBackspace)
	term.WaitGone("shift+← to select")
	term.Send(harness.KeyShiftLeft)
	term.WaitFor("shift+← to select")
	term.Type("x")
	term.WaitFor(func(s harness.Screen) bool { return !s.Contains("shift+← to select") && s.Contains(promptGlyph+" x") })
}
