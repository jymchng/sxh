package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// refusedFx is a finished turn of calls; a call whose refused is not
// empty was refused before it ran, without a prompt.
type refusedCall struct {
	name    string
	args    map[string]any
	out     string
	refused string
}

func refusedFx(t *testing.T, calls ...refusedCall) (*Model, *fx) {
	t.Helper()
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "go")
	for i, c := range calls {
		id := "c" + string(rune('1'+i))
		f.call("T1", id, c.name, c.args)
		if c.refused == "" {
			f.toolStarted("T1", id, c.name)
			f.resultWith("T1", id, c.out, false, nil)
			f.toolEnded("T1", id, c.name, false)
			continue
		}
		f.resultWith("T1", id, c.out, true, map[string]any{"refused": c.refused})
	}
	f.assistant("T1", "All done here.")
	f.finish("T1", state.TurnCompleted, "")
	return m, f
}

// Claude Code 2.1.358 (live at 120 columns, parity scenario norun: one
// call, three, three in one reply, mixed with calls that ran; refused by
// permissions.denyInsteadOfPrompting, a deny rule, a PreToolUse hook and
// dontAsk mode): a shell command refused without a prompt is a call
// that did not run, not one that failed.
func TestRefusedShellCallsDidNotRun(t *testing.T) {
	rm := func(n string) refusedCall {
		return refusedCall{"Bash", map[string]any{"command": "rm -rf build" + n}, "Permission to use Bash has been denied.", "permission"}
	}
	ls := refusedCall{"Bash", map[string]any{"command": "ls sub"}, "inner.txt", ""}
	read := refusedCall{"Read", map[string]any{"file_path": "notes.txt"}, "alpha", ""}
	for _, c := range []struct {
		name  string
		calls []refusedCall
		want  string
	}{
		{"one", []refusedCall{rm("0")}, "  Did not run 1 call\n  ⎿ \u00a0$ rm -rf build0\n  ⎿ \u00a0Not run · permission denied\n"},
		{"three", []refusedCall{rm("0"), rm("1"), rm("2")}, "  Did not run 3 calls\n  ⎿ \u00a0$ rm -rf build0\n  ⎿ \u00a03 actions not run · permission denied\n"},
		{"mixed", []refusedCall{ls, rm("0"), read}, "  Read 1 file, listed 1 directory, did not run 1 other call\n  ⎿ \u00a0$ rm -rf build0\n  ⎿ \u00a01 action not run · permission denied\n"},
		{"a hook", []refusedCall{{"Bash", map[string]any{"command": "rm -rf build0"}, "no shell here", "hook"}, read},
			"  Read 1 file, did not run 1 other call\n  ⎿ \u00a0$ rm -rf build0\n  ⎿ \u00a01 action not run · permission denied\n"},
	} {
		m, f := refusedFx(t, c.calls...)
		scr := screenText(m, f.s, 120, 20, opts())
		if !strings.Contains(scr, c.want) {
			t.Errorf("%s: want %q in:\n%s", c.name, c.want, scr)
		}
		if strings.Contains(scr, "failed") {
			t.Errorf("%s: a refused call counted as failed:\n%s", c.name, scr)
		}
	}
	// A command that ran and failed is still one that failed.
	m2 := New()
	f2 := newFx(t).withModel(m2)
	f2.startTurn("T1", "go")
	f2.runTool("T1", "c1", "Bash", map[string]any{"command": "false"}, "Exit code 1", true)
	f2.assistant("T1", "Done.")
	f2.finish("T1", state.TurnCompleted, "")
	if scr := screenText(m2, f2.s, 120, 20, opts()); strings.Contains(scr, "Did not run") || !strings.Contains(scr, "failed") {
		t.Errorf("a failed command:\n%s", scr)
	}
}

// A refused call of a tool with a row of its own shows the whole
// refusal, broken at words (same scenario: Write, Edit, WebFetch).
func TestRefusedCallShowsTheWholeRefusal(t *testing.T) {
	const text = "Permission for this tool use was denied. It requires approval, and this session has no approval surface: the setting permissions.denyInsteadOfPrompting is on, so calls that would ask are denied instead. The action was NOT performed; do not claim it succeeded."
	m, f := refusedFx(t, refusedCall{"Write", map[string]any{"file_path": "w.txt", "content": "x\n"}, text, "permission"})
	scr := screenText(m, f.s, 120, 20, opts())
	for _, want := range []string{"  ⎿ \u00a0Error: Permission for this tool use was denied.", "do not claim it succeeded."} {
		if !strings.Contains(scr, want) {
			t.Errorf("want %q in:\n%s", want, scr)
		}
	}
	// dontAsk mode's refusal: the advice to the model is not drawn.
	m, f = refusedFx(t, refusedCall{"Write", map[string]any{"file_path": "w.txt", "content": "x\n"},
		"Permission to use Write has been denied because sxh is running in don't ask mode. IMPORTANT: You *may* attempt to accomplish this action using other tools.", "permission"})
	scr = screenText(m, f.s, 120, 20, opts())
	if want := "  ⎿ \u00a0Error: Permission to use Write has been denied because sxh is running in don't ask mode.\n"; !strings.Contains(scr, want) || strings.Contains(scr, "IMPORTANT") {
		t.Errorf("want %q and no advice in:\n%s", want, scr)
	}
}

// A note to the model between two calls does not end their group
// (Claude Code 2.1.358, live, parity run oddnorun/mixed).
func TestNoteToTheModelDoesNotEndAGroup(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "go")
	f.call("T1", "c1", "Bash", map[string]any{"command": "rm -rf build1"})
	f.resultWith("T1", "c1", "Permission to use Bash has been denied.", true, map[string]any{"refused": "permission"})
	f.item("T1", state.ItemAPISystem, map[string]any{"text": "The user hasn't heard from you in a while."})
	f.runTool("T1", "c2", "Bash", map[string]any{"command": "ls sub"}, "inner.txt", false)
	f.item("T1", state.ItemAPISystem, map[string]any{"text": "Another note."})
	f.assistant("T1", "All done here.")
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 120, 20, opts())
	if want := "  Listed 1 directory, did not run 1 other call\n  ⎿ \u00a0$ rm -rf build1\n  ⎿ \u00a01 action not run · permission denied\n"; !strings.Contains(scr, want) {
		t.Errorf("want %q in:\n%s", want, scr)
	}
}
