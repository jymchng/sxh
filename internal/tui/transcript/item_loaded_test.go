package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// MEM-04: an instructions_loaded item renders as Claude Code's
// "⎿  Loaded <path>" line, one per file, with the path in bold.
func TestInstructionsLoadedLine(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "read calc")
	f.runTool("T1", "c1", "read_file", map[string]any{"path": "calc.py"}, "x = 1\n", false)
	f.item("T1", state.ItemInstructionsLoaded, map[string]any{
		"text": "Loaded .claude/rules/python.md", "call_id": "c1", "touched": "calc.py",
		"files": []map[string]any{{"path": "/home/dev/src/calc/.claude/rules/python.md", "display_path": ".claude/rules/python.md"}},
	})
	f.assistant("T1", "Done.")
	f.finish("T1", state.TurnCompleted, "")
	got := screenText(m, f.s, 80, 24, opts())
	if !strings.Contains(got, "⎿  Loaded .claude/rules/python.md") {
		t.Fatalf("no Loaded line:\n%s", got)
	}
	raw := strings.Join(m.View(f.s, 80, 24, opts()), "\n")
	if !strings.Contains(raw, "\x1b[1m.claude/rules/python.md") && !strings.Contains(raw, ";1m.claude/rules/python.md") {
		t.Fatalf("path not bold:\n%q", raw)
	}
}
