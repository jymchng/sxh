package tui

import (
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// TOOL-97: Claude Code's task list end to end. The model's TaskCreate
// and TaskUpdate calls draw nothing in the transcript; the panel under
// the spinner lists the tasks and the spinner says what the task in
// progress does; ctrl+t hides the panel, the row under the spinner then
// names the next task; idle, the panel stands on its own with its
// header and the blocked task's mark.
func TestTaskListPanel(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript("testdata/scripts/tasks.json"),
		Rules:    []harness.Rule{harness.Allow("Bash")},
		Env:      []string{"CLAUDE_CODE_ENABLE_TODO_TOOLS=1"},
	})
	term := f.start(classic)
	submit(term, "e2e tasks")
	s := term.WaitFlat("◼ Write alpha file")
	term.Checkpoint("under-spinner")
	for _, want := range []string{"Writing alpha file…", "⎿  ◼ Write alpha file", "◻ Write beta file", "ctrl+t to hide tasks"} {
		if !s.ContainsFlat(want) {
			t.Fatalf("%q missing:\n%s", want, s.Framed())
		}
	}
	term.Send(harness.KeyCtrlT)
	s = term.WaitFlat("Next: Write beta file")
	term.Checkpoint("hidden")
	if s.ContainsFlat("◻ Write gamma file") {
		t.Fatalf("panel still shown:\n%s", s.Framed())
	}
	term.WaitFlat("Tasks-done-marker.")
	// Idle: the footer's "ctrl+t to hide tasks" takes the place of
	// "? for shortcuts".
	s = term.WaitFor(harness.All("1/3 tasks done", harness.Not(hintInterrupt)))
	term.Checkpoint("idle")
	for _, want := range []string{"1/3 tasks done", "✔ Write alpha file", "◻ Write gamma file › blocked by #2"} {
		if !s.ContainsFlat(want) {
			t.Fatalf("%q missing:\n%s", want, s.Framed())
		}
	}
	for _, not := range []string{"● TaskCreate", "● TaskUpdate", "created successfully"} {
		if s.ContainsFlat(not) {
			t.Fatalf("%q on screen:\n%s", not, s.Framed())
		}
	}
}
