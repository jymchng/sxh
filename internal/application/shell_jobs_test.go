package application

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
)

// HUB-35: a running job that stopped at an unfinished line for 2 s waits
// for input (Claude Code 2.1.337: the exec tracker's `blocked`).
func TestShellJobWaiting(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		out     []string
		partial bool
		line    string
	}{
		{"no output", nil, false, ""},
		{"a complete line", []string{"one\n"}, false, "one"},
		{"a prompt", []string{"name? "}, true, "name?"},
		{"a prompt after lines", []string{"one\r\n", "name? "}, true, "name?"},
		{"blanks after a line", []string{"one\n", "  "}, true, "one"},
		{"blanks only", []string{"  "}, true, ""},
		{"colour only after a line", []string{"one\n\x1b[0m"}, false, "one"},
		{"a coloured prompt", []string{"\x1b[1mname?\x1b[0m "}, true, "name?"},
		{"a carriage return ends the line", []string{"50%\r"}, false, "50%"},
		{"the echo of typed keys", []string{"one\n", "ab"}, true, "ab"},
		{"the echo of a typed line", []string{"name? ", "bob\r\n"}, false, "name? bob"},
	} {
		j := &shellJob{ShellFacts: agents.ShellFacts{State: ShellJobRunning, StartedAt: t0}}
		for _, p := range tc.out {
			j.tail.write([]byte(p))
			j.LastLine, j.OutputAt = j.tail.line(), t0
		}
		if got := j.tail.partial(); got != tc.partial || j.LastLine != tc.line {
			t.Errorf("%s: partial %v line %q, want %v %q", tc.name, got, j.LastLine, tc.partial, tc.line)
		}
		// Waiting: an unfinished line, a last line, and 2 s of quiet.
		want := tc.partial && tc.line != ""
		if j.waiting(t0.Add(agents.ShellWaitAfter - time.Millisecond)) {
			t.Errorf("%s: waiting before %s of quiet", tc.name, agents.ShellWaitAfter)
		}
		if got := j.waiting(t0.Add(agents.ShellWaitAfter)); got != want {
			t.Errorf("%s: waiting %v after %s, want %v", tc.name, got, agents.ShellWaitAfter, want)
		}
		j.State = ShellJobDone
		if j.waiting(t0.Add(time.Minute)) {
			t.Errorf("%s: an ended job waits", tc.name)
		}
	}
}
