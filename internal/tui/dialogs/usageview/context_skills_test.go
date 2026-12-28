package usageview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Claude Code 2.1.358, live (OWN-122): "/context all" lists the skills
// largest first.
func TestContextAllListsSkillsLargestFirst(t *testing.T) {
	c := Context{Model: "claude-opus-5-6", ContextWindow: 400000, EstimatedTokens: 1000,
		Breakdown: map[string]int64{"skills": 900},
		Skills: []ContextSkill{{Name: "init", Tokens: 20}, {Name: "dataviz", Tokens: 480},
			{Name: "run", Tokens: 120}, {Name: "loop", Tokens: 120}, {Name: "claude-api", Tokens: 400}}}
	text := ansi.Strip(strings.Join(ContextLines(dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}, c, ContextOptions{All: true}, 120), "\n"))
	at := -1
	for _, n := range []string{"dataviz:", "claude-api:", "run:", "loop:", "init:"} {
		i := strings.Index(text, n)
		if i < at || i < 0 {
			t.Fatalf("%s out of order:\n%s", n, text)
		}
		at = i
	}
}
