package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// no-summary-after-tool-result: a turn whose last item is a tool result
// (which has no block of its own) still gets its closing row. After "No"
// on a permission prompt the call itself carries the interrupted row.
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
	// Claude Code 2.1.337 (BG-32): the denial that stops the turn draws
	// the call as one that did not run, interrupted; no row follows.
	if !strings.Contains(scr, "  Did not run 1 call (ctrl+o to expand)\n  ⎿  $ rm scratch.txt\n  ⎿  Interrupted · What should the agent do instead?") ||
		strings.Contains(scr, "∷") || strings.Contains(scr, "rejected") {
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

// The interrupted rows as Claude Code 2.1.337 (BG-32;
// docs/cc-parity/goal-deferral.md, W8 and W10). A call interrupted while
// it ran: the group row `No result recorded for 1 call`, its command and
// `⎿  Interrupted · …` (detailed: `● Bash(…)` and the row). A turn
// interrupted with no call in flight: the notice row `∷ Interrupted · …`
// at the left edge.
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
	// After a tool result, while the model thinks: the notice row too.
	f.startTurn("T3", "read it")
	f.runTool("T3", "c3", "read_file", map[string]any{"path": "notes.txt"}, "hello", false)
	f.finish("T3", state.TurnCancelled, "cancelled")
	scr := screenText(m, f.s, 80, 24, opts())
	for _, want := range []string{
		"  No result recorded for 1 call (ctrl+o to expand)\n  ⎿  $ sleep 60\n  ⎿  Interrupted · What should the agent do instead?\n",
		"Once upon a\n\n∷ Interrupted · What should the agent do instead?",
		"  Read 1 file (ctrl+o to expand)\n\n∷ Interrupted · What should the agent do instead?",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	if n := strings.Count(scr, "Interrupted"); n != 3 {
		t.Fatalf("%d interrupted rows, want 3:\n%s", n, scr)
	}
	o := opts()
	o.Detailed = true
	if scr := screenText(m, f.s, 80, 24, o); !strings.Contains(scr, "● Bash(sleep 60)\n  ⎿  Interrupted · What should the agent do instead?\n") {
		t.Fatalf("detailed:\n%s", scr)
	}
	// The colours are in the golden screen turn_endings-ansi.
}

// deniedFx is a turn whose shell call got a permission prompt that was
// denied with note; stop ends the turn as the denial does without a
// comment.
func deniedFx(t *testing.T, note string, stop bool) (*Model, *fx) {
	t.Helper()
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "clean up")
	f.call("T1", "c1", "execute_shell", map[string]any{"command": "rm scratch.txt"})
	f.permission("permission.requested", "a1", "T1", "execute_shell", "c1", "")
	f.permission("permission.denied", "a1", "T1", "execute_shell", "c1", note)
	f.result("T1", "c1", "permission denied", true)
	if stop {
		f.finish("T1", state.TurnCancelled, "cancelled")
	}
	return m, f
}

// A denied permission prompt as Claude Code 2.1.337 (BG-32, W10). Esc or
// "No" stops the turn: the call did not run and reads as interrupted,
// with no `Not run · rejected` and no `∷` row.
func TestDeniedPromptThatStopsTheTurn(t *testing.T) {
	for _, note := range []string{"", "cancelled by user"} {
		m, f := deniedFx(t, note, true)
		scr := screenText(m, f.s, 80, 12, opts())
		if !strings.Contains(scr, "  Did not run 1 call (ctrl+o to expand)\n  ⎿  $ rm scratch.txt\n  ⎿  Interrupted · What should the agent do instead?\n") {
			t.Fatalf("note %q:\n%s", note, scr)
		}
		o := opts()
		o.Detailed = true
		det := screenText(m, f.s, 80, 12, o)
		if !strings.Contains(det, "● Bash(rm scratch.txt)\n  ⎿  Interrupted · What should the agent do instead?\n") {
			t.Fatalf("note %q, detailed:\n%s", note, det)
		}
		for _, s := range []string{scr, det} {
			if strings.Contains(s, "rejected") || strings.Contains(s, "∷") || strings.Contains(s, "cancelled by user") || strings.Count(s, "Interrupted") != 1 {
				t.Fatalf("note %q: rows besides the interrupted call:\n%s", note, s)
			}
		}
	}
}

// "No, and tell the agent what to do differently": the turn goes on. The
// call did not run and reads `Not run · rejected`; the comment went to
// the model and is not drawn.
func TestDeniedPromptWithAComment(t *testing.T) {
	m, f := deniedFx(t, "keep the file", false)
	f.assistant("T1", "OK")
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 80, 12, opts())
	if !strings.Contains(scr, "  Did not run 1 call (ctrl+o to expand)\n  ⎿  $ rm scratch.txt\n  ⎿  Not run · rejected\n") {
		t.Fatalf("collapsed:\n%s", scr)
	}
	o := opts()
	o.Detailed = true
	det := screenText(m, f.s, 80, 12, o)
	if !strings.Contains(det, "● Bash(rm scratch.txt)\n  ⎿  Not run · rejected\n") {
		t.Fatalf("detailed:\n%s", det)
	}
	for _, s := range []string{scr, det} {
		if strings.Contains(s, "keep the file") || strings.Contains(s, "Interrupted") {
			t.Fatalf("comment or interrupted row drawn:\n%s", s)
		}
	}
	// Interrupted later, while the model writes: the rejected call stays
	// rejected and the turn gets the notice row.
	m2, g := deniedFx(t, "keep the file", false)
	g.assistant("T1", "Then I will")
	g.finish("T1", state.TurnCancelled, "cancelled")
	scr = screenText(m2, g.s, 80, 14, opts())
	if !strings.Contains(scr, "  ⎿  Not run · rejected\n") || !strings.Contains(scr, "\n∷ Interrupted · What should the agent do instead?") {
		t.Fatalf("rejected, then interrupted while writing:\n%s", scr)
	}
}

// Calls that did not run inside a larger group: `other call` after a
// part that counts calls (not after reasoning), the first such call's
// hint, the interrupted row, then the calls rejected with a comment as
// `1 action not run · rejected`.
func TestDeniedPromptsInAGroup(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "tidy")
	f.runTool("T1", "c0", "read_file", map[string]any{"path": "notes.txt"}, "hello", false)
	f.call("T1", "c1", "execute_shell", map[string]any{"command": "rm a.txt"})
	f.permission("permission.requested", "a1", "T1", "execute_shell", "c1", "")
	f.permission("permission.denied", "a1", "T1", "execute_shell", "c1", "use b.txt")
	f.result("T1", "c1", "permission denied", true)
	f.call("T1", "c2", "execute_shell", map[string]any{"command": "rm b.txt"})
	f.permission("permission.requested", "a2", "T1", "execute_shell", "c2", "")
	f.permission("permission.denied", "a2", "T1", "execute_shell", "c2", "cancelled by user")
	f.result("T1", "c2", "permission denied", true)
	f.finish("T1", state.TurnCancelled, "cancelled")
	scr := screenText(m, f.s, 80, 12, opts())
	want := "  Read 1 file, did not run 2 other calls (ctrl+o to expand)\n" +
		"  ⎿  $ rm a.txt\n" +
		"  ⎿  Interrupted · What should the agent do instead?\n" +
		"  ⎿  1 action not run · rejected\n"
	if !strings.Contains(scr, want) || strings.Contains(scr, "∷") {
		t.Fatalf("group:\n%s", scr)
	}
	o := opts()
	o.Detailed = true
	det := screenText(m, f.s, 80, 16, o)
	if !strings.Contains(det, "● Bash(rm a.txt)\n  ⎿  Not run · rejected\n") || !strings.Contains(det, "● Bash(rm b.txt)\n  ⎿  Interrupted · What should the agent do instead?\n") {
		t.Fatalf("detailed:\n%s", det)
	}
}

// A tool with its own rejected rows keeps them when the denial stops the
// turn, and no interrupted row follows (Claude Code: `Rejected write to
// notes.txt` and the content, nothing else).
func TestDeniedWriteThatStopsTheTurn(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "write it")
	f.call("T1", "c1", "write_file", map[string]any{"path": "notes.txt", "content": "hello\n"})
	f.permission("permission.requested", "a1", "T1", "write_file", "c1", "")
	f.permission("permission.denied", "a1", "T1", "write_file", "c1", "cancelled by user")
	f.result("T1", "c1", "permission denied", true)
	f.finish("T1", state.TurnCancelled, "cancelled")
	scr := screenText(m, f.s, 80, 12, opts())
	if !strings.Contains(scr, "Rejected write to notes.txt") || strings.Contains(scr, "Interrupted") || strings.Contains(scr, "∷") {
		t.Fatalf("rejected write:\n%s", scr)
	}
}
