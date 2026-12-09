package dialogs

import (
	"slices"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// ARCH-05: the ? panel lists the hint of a feature the daemon does not
// offer, dimmed, naming the missing capability; an offered one is plain.
func TestShortcutEntriesListGatedHintsWithTheirGate(t *testing.T) {
	env := Env{Keys: keymap.Default(), Gate: func(g string) bool { return g == keymap.FeatureFileList }}
	got := ShortcutEntries(env)
	if !slices.Contains(got, "! for shell mode · needs "+keymap.FeatureShellMode) {
		t.Errorf("gated hint not listed with its gate: %q", got)
	}
	if !slices.Contains(got, "@ for file paths") {
		t.Errorf("offered hint not plain: %q", got)
	}
}
