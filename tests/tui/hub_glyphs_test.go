package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// HUB-05, HUB-15 (agents view parity with Claude Code 2.1.336,
// docs/cc-parity/agents-hub-parity.md): a task dispatched from the hub
// shows Claude Code's row glyphs. While it starts or works the row spins
// with Claude Code's spinner (· ✢ * ✶ ✻ ✽, never the old braille) or
// holds a steady ✻ when quiet; once its turn ends the row shows ∙.
func TestHubRowGlyphsLikeClaudeCode(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	term.WaitFor("❯ ∙") // the finished session the hub came from

	term.Type("glyph-task")
	term.WaitFor("glyph-task")
	term.Send(harness.KeyEnter)
	deadline := time.Now().Add(harness.DefaultTimeout())
	for {
		s := term.Screen()
		if strings.ContainsAny(s.String(), "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏▲◐◇○") {
			t.Fatalf("a glyph Claude Code does not use:\n%s", s.Framed())
		}
		if s.Contains("∙ glyph-task") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the dispatched row did not finish with ∙:\n%s", s.Framed())
		}
		time.Sleep(20 * time.Millisecond)
	}
	term.Checkpoint("hub-glyphs-finished")
}
