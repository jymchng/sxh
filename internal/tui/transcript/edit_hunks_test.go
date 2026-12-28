package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// resultWith adds a tool result in the daemon's flat shape with extra
// content fields (edit, interrupted, exit_code).
func (f *fx) resultWith(turnID, callID, output string, isErr bool, extra map[string]any) *state.Item {
	c := map[string]any{"call_id": callID, "output": output, "is_error": isErr}
	for k, v := range extra {
		c[k] = v
	}
	return f.item(turnID, state.ItemToolResult, c)
}

func hunk(oldStart, newStart int, oldLines, newLines []string) map[string]any {
	return map[string]any{"old_start": oldStart, "new_start": newStart, "old_lines": oldLines, "new_lines": newLines}
}

func editData(path string, hunks ...map[string]any) map[string]any {
	return map[string]any{"edit": map[string]any{"path": path, "replacements": 1, "hunks": hunks}}
}

func bottomText(m *Model, f *fx, w, h int) string {
	m.Bottom()
	rows := strip(m.View(f.s, w, h, opts()))
	for i, r := range rows {
		rows[i] = strings.TrimRight(r, " ") // a diff's bands are padded (diffcolor_test.go)
	}
	return strings.Join(rows, "\n")
}

// REND-06 (tui/16): an applied edit shows file line numbers and three
// lines of context on each side, however much context the daemon's hunk
// and the call's old_string carry.
func TestEditDiffFileLineNumbersAndContext(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	args := map[string]any{
		"path": "calc.py", "old_string": "    return a * b\n\n\ndef div(a, b):",
		"new_string": "    return a * b\n\n\ndef mod(a, b):\n    return a % b\n\n\ndef div(a, b):",
	}
	f.call("T1", "c1", "Edit", args)
	f.toolStarted("T1", "c1", "Edit")
	// The daemon's hunk: lines 10…22 of the old file (the match on 13…16
	// with three lines around it).
	old := []string{"def mul(a, b):", "    # product", "    # of two", "    return a * b", "", "", "def div(a, b):", "    if b == 0:", "        raise ZeroDivisionError(\"division by zero\")", "    return a / b"}
	nw := append(append(append([]string{}, old[:6]...), "def mod(a, b):", "    return a % b", "", ""), old[6:]...)
	f.resultWith("T1", "c1", "edited calc.py", false, editData("calc.py", hunk(10, 10, old, nw)))
	f.toolEnded("T1", "c1", "Edit", false)
	want := "● Update(calc.py)\n" +
		"  ⎿ \u00a0Added 4 lines\n" +
		"      13      return a * b\n" +
		"      14\n" +
		"      15\n" +
		"      16 +def mod(a, b):\n" +
		"      17 +    return a % b\n" +
		"      18 +\n" +
		"      19 +\n" +
		"      20  def div(a, b):\n" +
		"      21      if b == 0:\n" +
		"      22          raise ZeroDivisionError(\"division by zero\")\n"
	got := bottomText(m, f, 80, 24)
	if !strings.Contains(got+"\n", want) {
		t.Errorf("edit diff:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "# of two") || strings.Contains(got, "return a / b") {
		t.Errorf("more than three context lines shown:\n%s", got)
	}
}

// A replaced line: removed before added, each with its own file's line
// number; two hunks are separated by "...".
func TestEditDiffReplacedLineAndHunkSeparator(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Edit", map[string]any{"path": "a.txt", "old_string": "v1", "new_string": "v2\nextra", "replace_all": true})
	f.toolStarted("T1", "c1", "Edit")
	f.resultWith("T1", "c1", "edited a.txt", false, editData("a.txt",
		hunk(7, 7, []string{"a", "b", "c", "x = v1", "d"}, []string{"a", "b", "c", "x = v2", "extra", "d"}),
		hunk(98, 99, []string{"p", "y = v1", "q"}, []string{"p", "y = v2", "extra", "q"}),
	))
	f.toolEnded("T1", "c1", "Edit", false)
	want := "  ⎿ \u00a0Added 4 lines, removed 2 lines\n" +
		"        7  a\n" +
		"        8  b\n" +
		"        9  c\n" +
		"       10 -x = v1\n" +
		"       10 +x = v2\n" +
		"       11 +extra\n" +
		"       12  d\n" +
		"      ...\n" +
		"       99  p\n" +
		"       99 -y = v1\n" +
		"      100 +y = v2\n" +
		"      101 +extra\n" +
		"      102  q\n"
	if got := bottomText(m, f, 80, 30); !strings.Contains(got+"\n", want) {
		t.Errorf("two hunks:\n%s\nwant:\n%s", got, want)
	}
}

// Without hunks (a daemon without edit_hunks) the diff is old_string
// against new_string, numbered from 1.
func TestEditDiffFallbackWithoutHunks(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "Edit", map[string]any{"path": "a.txt", "old_string": "one\ntwo", "new_string": "one\n2"}, "edited a.txt", false)
	want := "  ⎿ \u00a0Added 1 line, removed 1 line\n      1  one\n      2 -two\n      2 +2\n"
	if got := bottomText(m, f, 80, 24); !strings.Contains(got+"\n", want) {
		t.Errorf("fallback diff:\n%s\nwant:\n%s", got, want)
	}
}

// REND-06 (tui/44): a rejected edit reads "Rejected update to <file>" and
// keeps its diff, with the file's line numbers from the tool.preview that
// preceded the prompt, and then from the denied result.
func TestRejectedEditKeepsDiff(t *testing.T) {
	want := "● Update(README.md)\n" +
		"  ⎿ \u00a0Rejected update to README.md\n" +
		"      1 -# toybox\n" +
		"      1 +# toybox demo\n" +
		"      2\n" +
		"      3  A tiny sandbox project used for terminal UI research.\n" +
		"      4\n"
	old := []string{"# toybox", "", "A tiny sandbox project used for terminal UI research.", ""}
	nw := []string{"# toybox demo", "", "A tiny sandbox project used for terminal UI research.", ""}
	for _, src := range []string{"preview", "result"} {
		t.Run(src, func(t *testing.T) {
			m := New()
			f := newFx(t).withModel(m)
			f.at = t0.Add(-time.Minute)
			f.startTurn("T1", "x")
			f.call("T1", "c1", "Edit", map[string]any{"path": "README.md", "old_string": "# toybox", "new_string": "# toybox demo"})
			if src == "preview" {
				f.sync(f.live("tool.preview", map[string]any{"turn_id": "T1", "call_id": "c1", "tool": "Edit", "preview": editData("README.md", hunk(1, 1, old, nw))}))
			}
			f.permission("permission.requested", "a1", "T1", "Edit", "c1", "")
			f.permission("permission.denied", "a1", "T1", "Edit", "c1", "")
			if src == "result" {
				f.resultWith("T1", "c1", "denied by permission policy: user", true, editData("README.md", hunk(1, 1, old, nw)))
			} else {
				f.result("T1", "c1", "denied by permission policy: user", true)
			}
			got := bottomText(m, f, 80, 24)
			if !strings.Contains(got+"\n", want) {
				t.Errorf("rejected edit:\n%s\nwant:\n%s", got, want)
			}
			if strings.Contains(got, "Not run") || strings.Contains(got, "denied by permission policy") {
				t.Errorf("a rejected edit shows only the rejection row and the diff:\n%s", got)
			}
		})
	}
}

// The reviewer's comment went to the model and is not drawn (Claude Code
// 2.1.337: `Rejected write to notes2.txt`, nothing after; BG-32, W10),
// and a rejected write keeps its content.
func TestRejectedEditNoteAndRejectedWrite(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Edit", map[string]any{"path": "a.go", "old_string": "x", "new_string": "y"})
	f.permission("permission.requested", "a1", "T1", "Edit", "c1", "")
	f.permission("permission.denied", "a1", "T1", "Edit", "c1", "use z instead")
	f.result("T1", "c1", "denied by permission policy: user", true)
	f.call("T1", "c2", "Write", map[string]any{"path": "n.txt", "content": "one\ntwo\n"})
	f.permission("permission.requested", "a2", "T1", "Write", "c2", "")
	f.permission("permission.denied", "a2", "T1", "Write", "c2", "")
	f.result("T1", "c2", "denied by permission policy: user", true)
	got := bottomText(m, f, 80, 24)
	for _, want := range []string{
		"  ⎿ \u00a0Rejected update to a.go\n      1 -x\n      1 +y\n",
		"● Write(n.txt)\n  ⎿ \u00a0Rejected write to n.txt\n      1 one\n      2 two\n",
	} {
		if !strings.Contains(got+"\n", want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Wrote 2 lines") {
		t.Errorf("a rejected write must not read as written:\n%s", got)
	}
	// The detailed view names the refused file by its absolute path, as
	// Claude Code's (capture e3-write-esc-verbose).
	o := opts()
	o.Detailed, o.Workspace = true, "/home/dev/src/calc"
	m.Bottom()
	if detailed := strings.Join(strip(m.View(f.s, 80, 24, o)), "\n"); !strings.Contains(detailed, "  ⎿ \u00a0Rejected write to /home/dev/src/calc/n.txt\n") {
		t.Errorf("detailed view:\n%s", detailed)
	}
	if strings.Contains(got, "use z instead") {
		t.Errorf("the comment is drawn:\n%s", got)
	}
}

// COMP-32 (side-by-side 9.1): a call cut short by an interrupt shows only
// "Interrupted · …", never the tool's cancellation text.
func TestInterruptedToolHidesCancellationText(t *testing.T) {
	cases := []struct {
		name   string
		output string
		extra  map[string]any
		status string
	}{
		{"marked", "context canceled", map[string]any{"interrupted": true}, state.TurnCancelled},
		{"marked with other text", "command killed", map[string]any{"interrupted": true, "exit_code": -1}, state.TurnInterrupted},
		{"legacy text", "context canceled", nil, state.TurnCancelled},
		{"legacy aborted", "tool execution aborted: context canceled", nil, state.TurnInterrupted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New()
			f := newFx(t).withModel(m)
			f.at = t0.Add(-time.Minute)
			f.startTurn("T1", "x")
			f.call("T1", "c1", "Bash", map[string]any{"command": "sleep 30 && echo finished"})
			f.toolStarted("T1", "c1", "Bash")
			f.resultWith("T1", "c1", tc.output, true, tc.extra)
			f.toolEnded("T1", "c1", "Bash", true)
			f.finish("T1", tc.status, "")
			got := bottomText(m, f, 80, 24)
			// Claude Code 2.1.337 (BG-32): the group row of a call
			// interrupted while it ran, its command, the interrupted row.
			if !strings.Contains(got, "  No result recorded for 1 call\n  ⎿ \u00a0$ sleep 30 && echo finished\n  ⎿ \u00a0Interrupted · What should sxh do instead?") {
				t.Errorf("no interrupted row under the call:\n%s", got)
			}
			if strings.Contains(got, "Error") || strings.Contains(got, "context canceled") || strings.Contains(got, "killed") {
				t.Errorf("cancellation text shown:\n%s", got)
			}
			if strings.Count(got, "Interrupted") != 1 {
				t.Errorf("the interrupted row shows once:\n%s", got)
			}
		})
	}
	// A real failure in a cancelled turn stays an error.
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Bash", map[string]any{"command": "false"})
	f.toolStarted("T1", "c1", "Bash")
	f.resultWith("T1", "c1", "boom", true, map[string]any{"exit_code": 1})
	f.toolEnded("T1", "c1", "Bash", true)
	f.finish("T1", state.TurnCancelled, "")
	// Collapsed, the failure folds into its group as "· 1 failed"
	// (REND-24); its own row, expanded, keeps the error.
	if got := bottomText(m, f, 80, 24); !strings.Contains(got, "  Ran 1 shell command · 1 failed") {
		t.Errorf("a failed call of a cancelled turn counts as failed:\n%s", got)
	}
	o := opts()
	o.Detailed = true
	if got := strings.Join(strip(m.View(f.s, 80, 24, o)), "\n"); !strings.Contains(got, "● Bash(false)\n  ⎿ \u00a0Error: Exit code 1") {
		t.Errorf("a failed call of a cancelled turn keeps its error:\n%s", got)
	}
}
