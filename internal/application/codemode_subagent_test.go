package application

import "testing"

// CODEMODE-08: a subagent works in Code Mode when its parent does and
// its tools list names REPL, or it is a fork.
func TestSubagentCodeMode(t *testing.T) {
	on := map[string]string{ConfigCodeMode: "on"}
	cases := []struct {
		parent map[string]string
		fork   bool
		tools  []string
		want   bool
	}{
		{on, false, []string{"Read", "REPL"}, true},
		{on, false, []string{"Read", "Bash"}, false},
		{on, false, nil, false},
		{on, true, nil, true},
		{map[string]string{}, false, []string{"REPL"}, false},
		{map[string]string{ConfigCodeMode: "off"}, true, []string{"REPL"}, false},
	}
	for i, c := range cases {
		if got := subagentCodeMode(c.parent, c.fork, c.tools); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}
