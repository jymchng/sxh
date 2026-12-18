package dialogs

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

func capTasks(sts ...string) state.TaskList {
	names := []string{"Write alpha file", "Write beta file", "Write gamma file"}
	var l state.TaskList
	for i, st := range sts {
		l.Tasks = append(l.Tasks, state.Task{ID: string(rune('1' + i)), Subject: names[i], Status: st, ActiveForm: strings.Replace(names[i], "Write", "Writing", 1)})
	}
	return l
}

// TOOL-97: the panel as Claude Code draws it (captures cap01, cap04,
// cap07 and cap10 of docs/cc-parity/captures/tasks).
func TestTaskPanelAsClaudeCode(t *testing.T) {
	e := env(nil)
	now := time.Unix(1000, 0)
	// cap01: under the spinner.
	l := capTasks(state.TaskInProgress, state.TaskPending, state.TaskPending)
	if got := plain(TaskPanel(e.Theme, e.Glyphs, l, 120, 40, true, now)); got != "  ⎿ \u00a0◼ Write alpha file\n     ◻ Write beta file\n     ◻ Write gamma file" {
		t.Fatalf("cap01:\n%s", got)
	}
	// cap04: idle, with its header.
	l = capTasks(state.TaskCompleted, state.TaskInProgress, state.TaskPending)
	if got := plain(TaskPanel(e.Theme, e.Glyphs, l, 120, 40, false, now)); got != "  1/3 tasks done · 1 in progress\n  ✔ Write alpha file\n  ◼ Write beta file\n  ◻ Write gamma file" {
		t.Fatalf("cap04:\n%s", got)
	}
	ansiOut := strings.Join(TaskPanel(e.Theme, e.Glyphs, l, 120, 40, false, now), "\n")
	for _, want := range []string{"\x1b[9", "38;5;114m✔"} {
		if !strings.Contains(ansiOut, want) {
			t.Fatalf("missing %q in %q", want, ansiOut)
		}
	}
	// cap07: a pending task blocked by an open one.
	l.Tasks[2].BlockedBy = []string{"2"}
	l.Tasks[1].Subject = "Write beta file v2"
	if got := plain(TaskPanel(e.Theme, e.Glyphs, l, 120, 40, false, now)); !strings.HasSuffix(got, "  ◻ Write gamma file › blocked by #2") {
		t.Fatalf("cap07:\n%s", got)
	}
	// cap10: eight tasks, five rows; the completed one long ago goes last.
	var many state.TaskList
	for i, n := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight"} {
		st := state.TaskPending
		switch i {
		case 0:
			st = state.TaskCompleted
		case 1:
			st = state.TaskInProgress
		}
		many.Tasks = append(many.Tasks, state.Task{ID: string(rune('1' + i)), Subject: "Step " + n, Status: st})
	}
	want := "  1/8 tasks done · 1 in progress\n  ◼ Step two\n  ◻ Step three\n  ◻ Step four\n  ◻ Step five\n  ◻ Step six\n  … +3 tasks (2 open, 1 done)"
	if got := plain(TaskPanel(e.Theme, e.Glyphs, many, 120, 40, false, now)); got != want {
		t.Fatalf("cap10:\n%s\nwant\n%s", got, want)
	}
	// A task completed in the last 30 s comes first.
	many.CompletedAt = map[string]time.Time{"1": now.Add(-10 * time.Second)}
	if got := plain(TaskPanel(e.Theme, e.Glyphs, many, 120, 40, false, now)); !strings.Contains(got, "  ✔ Step one\n  ◼ Step two") || !strings.Contains(got, "(open)") {
		t.Fatalf("recent first:\n%s", got)
	}
	if TaskPanelRows(10) != 0 || TaskPanelRows(17) != 3 || TaskPanelRows(18) != 4 || TaskPanelRows(50) != 5 {
		t.Fatal("rows")
	}
	if nt, _ := NextTask(l); nt.ID != "3" {
		// gamma is blocked by #2 but the only pending one.
		t.Fatalf("next %+v", nt)
	}
	checkWidth(t, TaskPanel(e.Theme, e.Glyphs, l, 30, 40, true, now), 30)
}
