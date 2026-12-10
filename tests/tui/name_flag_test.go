package tui

import (
	"strings"
	"testing"
)

// Claude Code 2.1.339: a name given with --name is the session's own
// name, shown at the right of the prompt box's top rule.
func TestNameFlagShowsOnDivider(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal, "--name", "parser-work")
	s := waitIdle(term)
	row := s.Row("parser-work")
	if row < 0 || !strings.Contains(s.Lines[row], "─") {
		t.Fatalf("the name is not on the prompt box's rule:\n%s", s.Framed())
	}
}
