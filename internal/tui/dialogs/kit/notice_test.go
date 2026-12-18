package kit

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TestNoticeConnectorGap: a notice's first row is "  ⎿ " and a no-break
// space, as Claude Code 2.1.351 writes its result rows
// ("⎿  Session renamed to: …"); the ASCII glyphs keep a space.
func TestNoticeConnectorGap(t *testing.T) {
	n := NewNotice("notice", theme.Text, "Session renamed to: x", "second")
	env := testEnv()
	if got := plain(n.View(env, 60, 10)); got != "  ⎿  Session renamed to: x\n     second" {
		t.Errorf("unicode: %q", got)
	}
	env.Glyphs = term.ASCIIGlyphs
	if got := plain(n.View(env, 60, 10)); got != "  "+term.ASCIIGlyphs.Gutter+"  Session renamed to: x\n     second" {
		t.Errorf("ascii: %q", got)
	}
}
