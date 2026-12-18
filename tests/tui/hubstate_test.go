package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// HUB-03 (hubstate, owner report 2026-12-18): the agents view groups a
// dispatched session as Claude Code 2.1.351's does, by the state its
// end-of-turn classifier gives (docs/cc-parity/captures/cc-2.1.351/
// hubstate). A turn that says it goes on stays under Working with the
// classifier's detail (sxh listed it under Completed); a reply that
// finishes it moves it to Completed with its answer; a turn that ends
// on a question is under Needs input with the question.
func TestHubGroupsByTheJobStateLikeClaudeCode(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	term.WaitFor("❯ ✻ current session")

	term.Type("e2e hubstate deploy")
	term.WaitFor("e2e hubstate deploy")
	term.Send(harness.KeyEnter)
	s := term.WaitFor(harness.All("1 working", "waiting on the deploy"))
	if !rowBetween(s, "waiting on the deploy", "  Working", "  Completed") {
		t.Fatalf("the session that goes on is not under Working:\n%s", s.Framed())
	}
	if row := rowWith(s, "waiting on the deploy"); !strings.Contains(row, "✻ ") {
		t.Fatalf("a session at work without a turn holds a steady ✻: %q\n%s", row, s.Framed())
	}
	term.Checkpoint("hubstate-working")

	// A reply finishes it: Working (its turn), then Completed with the
	// answer.
	term.Send(harness.KeySpace)
	term.WaitFor("❯ reply")
	term.Type("e2e hubstate finish")
	term.Send(harness.KeyEnter)
	// A session at work without a turn takes a reply as a new turn (a
	// running one is steered).
	term.WaitFor("sent · a new turn started")
	term.Send(harness.KeyEsc)
	s = term.WaitFor(harness.All(hubPlaceholder, "1 completed", "Shipped-it-marker."))
	if !rowBetween(s, "Shipped-it-marker.", "  Completed", hubPlaceholder) || s.Contains("1 working") {
		t.Fatalf("the finished session is not under Completed:\n%s", s.Framed())
	}
	term.Checkpoint("hubstate-completed")

	// A turn that ends on a question needs input, and reads it.
	term.Type("e2e hubstate ask")
	term.WaitFor("e2e hubstate ask")
	term.Send(harness.KeyEnter)
	s = term.WaitFor(harness.All("2 awaiting input", "Which region should I use, eu or us?"))
	if !rowBetween(s, "Which region should I use", "  Needs input", "  Working") && !rowBetween(s, "Which region should I use", "  Needs input", "  Completed") {
		t.Fatalf("the question is not under Needs input:\n%s", s.Framed())
	}
	if row := rowWith(s, "Which region should I use"); !strings.Contains(row, "✻ ") {
		t.Fatalf("the waiting row %q:\n%s", row, s.Framed())
	}
	term.Checkpoint("hubstate-needs-input")
}
