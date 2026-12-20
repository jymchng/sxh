package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// pickerRow is the second row of a session in the /resume picker, as
// Claude Code 2.1.351's: the age, the branch and the transcript's size.
var pickerRow = regexp.MustCompile(`ago · \S+ · [0-9.]+(B|KB|MB)`)

// SESS-03: the /resume picker lists a session by its first prompt with
// the size of its transcript, leaves out a session nothing was asked in,
// and Enter resumes the session.
func TestResumePickerAsClaudeCode(t *testing.T) {
	harness.Require(t)
	f := newFixture(t)
	first := f.start(normal)
	submit(first, "e2e hello")
	first.WaitFlat("scripted fake provider.")
	waitIdle(first)
	id := f.sessionID()
	if code := f.exit(first); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	first.Close()

	// A session nothing is asked in.
	empty := f.open(normal)
	waitReady(empty)
	eventually(t, "the second session", func() bool { return len(f.sessions()) == 2 })
	if code := f.exit(empty); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	empty.Close()

	term := f.open(normal)
	waitReady(term)
	eventually(t, "the third session", func() bool { return len(f.sessions()) == 3 })
	term.Type("/resume")
	term.WaitFlat("/resume")
	term.Send(harness.KeyEnter)
	s := term.WaitFor(pickerRow)
	term.Checkpoint("picker")
	lines := strings.Split(s.String(), "\n")
	rows := 0
	for i, l := range lines {
		if !pickerRow.MatchString(l) {
			continue
		}
		rows++
		if i == 0 || !strings.Contains(lines[i-1], "e2e hello") {
			t.Fatalf("the row above the facts is not the first prompt:\n%s", s.Framed())
		}
	}
	if rows != 1 {
		t.Fatalf("%d sessions listed, want the one with a prompt:\n%s", rows, s.Framed())
	}
	if !s.ContainsFlat("space to preview · enter to resume · ctrl+a to show all projects") {
		t.Fatalf("the hint:\n%s", s.Framed())
	}

	term.Send(harness.KeyEnter)
	s = term.WaitFlat("scripted fake provider.")
	waitIdle(term)
	term.Checkpoint("resumed")
	if !s.ContainsFlat(promptGlyph + " e2e hello") {
		t.Fatalf("the resumed prompt:\n%s", s.Framed())
	}
	// The next prompt continues that session.
	submit(term, "e2e hello again")
	eventually(t, "the second turn in the resumed session", func() bool {
		return len(f.turnStatuses(id)) == 2
	})
	waitIdle(term)
}
