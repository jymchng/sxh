package hooks

import "testing"

// CODEMODE-10: a matcher selects REPL only when it spells its whole name.
func TestCodeModeMatcherWholeName(t *testing.T) {
	for _, c := range []struct {
		matcher, subject string
		want             bool
	}{
		{"*", "REPL", false},
		{"", "REPL", false},
		{"REPL", "REPL", true},
		{"Bash|REPL", "REPL", true},
		{"RE.*", "REPL", false},
		{"^REPL$", "REPL", true},
		{"*", "Bash", true},
		{"", "Poll", false},
	} {
		if got := Match(c.matcher, c.subject); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.matcher, c.subject, got, c.want)
		}
	}
}
