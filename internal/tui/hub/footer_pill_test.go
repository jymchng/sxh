package hub

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// 14:319 (footer-parity.md §1.5, Claude Code 2.1.339): the
// background-tasks pill is drawn in the `background` colour (indexed 44
// on the dark theme: `1 shell` in 38;5;44), reversed over its text
// alone when it has the focus (7;38;5;44), with no padding.
func TestFooterPillColour(t *testing.T) {
	th := theme.Default()
	c := statusline.Ctx{Theme: th}
	if got := th.Spec(theme.Background).FG; got != ansi.IndexedColor(44) {
		t.Fatalf("the dark theme's background colour = %v, want 44", got)
	}
	plain := pill(c, "1 shell", false)
	if !strings.Contains(plain, "38;5;44") || strings.Contains(plain, "\x1b[7") || strings.Contains(plain, ";7;") || strings.Contains(plain, ";7m") {
		t.Fatalf("unfocused pill = %q", plain)
	}
	focused := pill(c, "1 shell", true)
	if !strings.Contains(focused, "38;5;44") || !(strings.Contains(focused, "\x1b[7;") || strings.Contains(focused, ";7m") || strings.Contains(focused, ";7;")) {
		t.Fatalf("focused pill = %q, want reverse 44", focused)
	}
	for _, s := range []string{plain, focused} {
		if ansi.Strip(s) != "1 shell" {
			t.Fatalf("the pill has no padding: %q", ansi.Strip(s))
		}
	}
	// The hints beside it are dim (Subtle, 248 on the dark theme since Claude Code 2.1.348).
	if got := th.Spec(theme.Subtle).FG; got != ansi.IndexedColor(248) {
		t.Fatalf("subtle = %v, want 248", got)
	}
}
