package application

import "testing"

// AGENT-06: a running subagent's lastToolInfo as Claude Code builds it
// (R1r and xqs over its ended calls).
func TestLastToolInfoAsClaudeCode(t *testing.T) {
	mark := func(tool, summary, command string) toolCallMark {
		return toolCallMark{kind: searchOrRead(tool, command), label: toolLabel(tool, summary)}
	}
	for _, c := range []struct {
		calls []toolCallMark
		want  string
	}{
		{nil, ""},
		{[]toolCallMark{mark("Read", "calc.py", "")}, "Read: calc.py"},
		{[]toolCallMark{mark("Grep", "def ", ""), mark("Glob", "*.py", ""), mark("Read", "a.py", ""), mark("Read", "b.py", ""), mark("Bash", "", "cat c.py")}, "Searching for 2 patterns, reading 3 files…"},
		{[]toolCallMark{mark("Read", "a.py", ""), mark("Read", "b.py", "")}, "Reading 2 files…"},
		{[]toolCallMark{mark("Grep", "x", ""), mark("Edit", "a.py", "")}, "Update: a.py"},
		{[]toolCallMark{mark("Edit", "a.py", ""), mark("Grep", "x", ""), mark("Grep", "y", "")}, "Searching for 2 patterns…"},
		{[]toolCallMark{mark("Bash", "Run the tests", "go test ./...")}, "Bash: Run the tests"},
	} {
		if got := lastToolInfo(c.calls); got != c.want {
			t.Errorf("%v: %q, want %q", c.calls, got, c.want)
		}
	}
}
