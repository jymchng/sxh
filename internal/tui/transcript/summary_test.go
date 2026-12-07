package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// no-summary-after-tool-result: a turn whose last item is a tool result
// (which has no block of its own) still gets its closing row. After "No"
// on a permission prompt that row is the interrupted prompt.
func TestClosingRowAfterToolResult(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "clean up")
	f.call("T1", "c1", "execute_shell", map[string]any{"command": "rm scratch.txt"})
	f.permission("permission.requested", "a1", "T1", "execute_shell", "c1", "")
	f.permission("permission.denied", "a1", "T1", "execute_shell", "c1", "")
	f.result("T1", "c1", "permission denied", true)
	f.finish("T1", state.TurnInterrupted, "")
	scr := screenText(m, f.s, 80, 12, opts())
	if !strings.Contains(scr, "\n∷ Interrupted · What should the agent do instead?") {
		t.Fatalf("interrupted row missing after a tool result:\n%s", scr)
	}

	m2 := New()
	g := newFx(t).withModel(m2)
	g.at = t0.Add(-time.Minute)
	g.startTurn("T1", "count")
	g.runTool("T1", "c1", "execute_shell", map[string]any{"command": "seq 1 3"}, "1\n2\n3\n", false)
	g.finish("T1", state.TurnCompleted, "")
	if scr := screenText(m2, g.s, 80, 12, opts()); !strings.Contains(scr, "✻ ") || !strings.Contains(scr, "· done ") {
		t.Fatalf("summary row missing after a tool result:\n%s", scr)
	}
}

// The interrupted rows as Claude Code 2.1.337 (BG-32): under the tool
// call that was running, `⎿  Interrupted · …` all dim; for a turn
// interrupted with no call in flight, the notice row `∷ Interrupted · …`
// in dim italics at the left edge.
func TestInterruptedRowsAsClaudeCode(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "run it")
	f.call("T1", "c1", "execute_shell", map[string]any{"command": "sleep 60"})
	f.finish("T1", state.TurnCancelled, "cancelled")
	f.startTurn("T2", "write a story")
	f.assistant("T2", "Once upon a")
	f.finish("T2", state.TurnCancelled, "cancelled")
	scr := screenText(m, f.s, 80, 16, opts())
	if !strings.Contains(scr, "● Bash(sleep 60)\n  ⎿  Interrupted · What should the agent do instead?\n") ||
		!strings.Contains(scr, "Once upon a\n\n∷ Interrupted · What should the agent do instead?") ||
		strings.Count(scr, "Interrupted") != 2 {
		t.Fatalf("interrupted rows:\n%s", scr)
	}
	// The colours are in the golden screen turn_endings-ansi.
}
