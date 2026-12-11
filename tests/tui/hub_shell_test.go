package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// HUB-25, HUB-26, HUB-27 (agents view parity with Claude Code 2.1.337,
// docs/cc-parity/agents-hub-parity.md §9): `sxh agents` starts on
// `nothing running` (the session that holds the hub is not listed); a
// `!` shell job is live at once under Working with its last output line,
// its command never comes back into the input, Ctrl+X stops it and the
// row then reads `stopped` under Completed; a finished job reads its
// last line, a failed one `exit N — line`. Leaving the hub deletes the
// holder session.
func TestHubShellJobsLikeClaudeCode(t *testing.T) {
	f := newFixture(t)
	term := f.open(normal, "agents")
	term.WaitFor(hubPlaceholder)
	s := term.WaitFor("nothing running")
	if s.Contains("Completed\n") && s.Contains("∙") {
		t.Fatalf("a fresh hub lists a session:\n%s", s.Framed())
	}
	holders := 0
	for _, ss := range f.sessions() {
		if md, _ := ss["metadata"].(map[string]any); md["hub_holder"] != nil {
			holders++
		}
	}
	if holders != 1 {
		t.Fatalf("%d holder sessions in sxh-daemon, want 1: %v", holders, f.sessions())
	}

	// A long job: under Working, with its last line, while it runs.
	term.Type("!for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do echo tick $i; sleep 1; done")
	term.Send(harness.KeyEnter)
	term.WaitFor("1 working")
	// The output is sampled every 2 s, as Claude Code samples it.
	s = term.WaitFor(func(s harness.Screen) bool { return strings.Contains(rowWith(s, "for i in…"), " tick ") })
	row := rowWith(s, "for i in…")
	if !strings.HasPrefix(row, "❯ ") || s.Contains("not dispatched") || !rowBetween(s, "for i in…", "  Working", "  Completed") {
		t.Fatalf("the running job row:\n%s", s.Framed())
	}
	if strings.ContainsAny(s.String(), "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏") || strings.Contains(row, "idle") {
		t.Fatalf("the running job row is not Claude Code's:\n%s", s.Framed())
	}
	term.Checkpoint("hub-shell-job-working")

	// Jobs that end: the last line, and the exit code with it.
	term.Type("!echo a1")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("∙ echo a1", "1 working · 1 completed"))
	term.Type("!echo bad; exit 3")
	term.Send(harness.KeyEnter)
	s = term.WaitFor(harness.All("exit 3 — bad", "1 working · 2 completed"))
	if got := strings.Fields(rowWith(s, "∙ echo a1")); len(got) < 5 || got[len(got)-2] != "a1" {
		t.Fatalf("the finished job row %q:\n%s", got, s.Framed())
	}

	// Ctrl+X stops the running job: `stopped`, under Completed.
	// Up, one row at a time (the group header is a row too).
	for i := 0; i < 8; i++ {
		before := term.Screen()
		if strings.HasPrefix(rowWith(before, "for i in…"), "❯ ") {
			break
		}
		k := harness.KeyUp
		if strings.HasPrefix(rowWith(before, "  Working"), "❯") || strings.Contains(before.String(), "❯ Working") {
			k = harness.KeyDown
		}
		term.Send(k)
		mark := rowWith(before, "❯ ")
		term.WaitFor(func(s harness.Screen) bool { return rowWith(s, "❯ ") != mark })
	}
	if row := rowWith(term.Screen(), "for i in…"); !strings.HasPrefix(row, "❯ ") {
		t.Fatalf("the running job is not selected:\n%s", term.Screen().Framed())
	}
	term.Send(harness.Ctrl('x'))
	term.WaitFor("stopped · ctrl+x again to remove")
	s = term.WaitFor("3 completed")
	if row := rowWith(s, "for i in…"); !strings.Contains(row, " stopped ") || strings.Contains(row, "tick") || s.Contains("working") {
		t.Fatalf("the stopped job row %q:\n%s", row, s.Framed())
	}
	term.Checkpoint("hub-shell-jobs-ended")
	if s.Contains("not dispatched") || s.Contains("exited") {
		t.Fatalf("a dispatch notice:\n%s", s.Framed())
	}

	// Leaving the hub deletes the holder; the jobs stay.
	term.Send(harness.Ctrl('c'))
	term.Send(harness.Ctrl('c'))
	eventually(t, "the holder session deleted at exit", func() bool {
		for _, ss := range f.sessions() {
			if md, _ := ss["metadata"].(map[string]any); md["hub_holder"] != nil {
				return false
			}
		}
		return true
	})
	if n := len(f.sessions()); n != 3 {
		t.Fatalf("%d sessions after the hub left, want the 3 jobs", n)
	}
}

// rowWith is the first screen row that contains text ("" when none).
func rowWith(s harness.Screen, text string) string {
	for _, l := range strings.Split(s.String(), "\n") {
		if strings.Contains(l, text) {
			return l
		}
	}
	return ""
}

// rowBetween reports whether the row holding text comes after the
// section header above and before the one below (absent counts as the
// end of the screen).
func rowBetween(s harness.Screen, text, above, below string) bool {
	all := s.String()
	a, r, b := strings.Index(all, above), strings.Index(all, text), strings.Index(all, below)
	return a >= 0 && r > a && (b < 0 || r < b)
}
