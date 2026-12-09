package transcript

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TestLargeMCPWarning (EXT-08 (3)): Claude Code's warning row above an
// MCP result estimated over 10,000 tokens.
func TestLargeMCPWarning(t *testing.T) {
	c := RenderCtx{W: 100, O: Options{Theme: theme.Default(), Glyphs: term.Unicode}}
	big := strings.Repeat("x", 49_200)
	if got := largeMCPWarning("mcp__github__search", big, c).plain(); got != "⚠ Large MCP response (~12.3k tokens) · can fill context quickly" {
		t.Fatalf("warning %q", got)
	}
	if largeMCPWarning("Read", big, c) != nil || largeMCPWarning("mcp__github__search", strings.Repeat("x", 40_000), c) != nil {
		t.Fatal("warning for another tool or a result at the limit")
	}
	v := toolView{name: "mcp__github__search", output: big, phase: phaseOK}
	rows := toolRows(v, c)
	if len(rows) < 2 || !strings.Contains(rows[0].plain(), "Large MCP response (~12.3k tokens)") || !strings.Contains(rows[1].plain(), "xxx") {
		t.Fatalf("rows: %d, first %q", len(rows), rows[0].plain())
	}
}
