package state

import "testing"

// The condition of a goal's first prompt, in the texts the daemon sends
// now (Claude Code 2.1.351) and in older sessions.
func TestGoalStartCondition(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"<command-name>/goal</command-name>\n            <command-message>goal</command-message>\n            <command-args>tests pass</command-args>\n\n\n<local-command-stdout>Goal set: tests pass</local-command-stdout>\n\n\nA session-scoped Stop hook is now active with condition: \"tests pass\". Briefly acknowledge the goal…", "tests pass"},
		{"Goal set: the file done.txt exists", "the file done.txt exists"},
		{"Work toward this goal and stop when it is met: all tests pass\n(The goal was set with /goal.)", "all tests pass"},
		{"Work toward this goal and stop when it is met: x. Evaluator: y", "x"},
	} {
		if got := GoalStartCondition(c.text); got != c.want {
			t.Errorf("GoalStartCondition(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}
