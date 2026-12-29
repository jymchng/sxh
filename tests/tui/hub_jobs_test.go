package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// HUB-30, HUB-32 (agents view parity with Claude Code 2.1.337,
// docs/cc-parity/agents-hub-parity.md §10): Enter on a `!` job opens its
// raw output on the whole screen, the keys typed there are the job's
// input, Ctrl+C stops it (`That session was stopped`), Ctrl+Z returns; a
// finished job's output ends with `— done · ctrl+z to return —`; a
// stopped job has none (`Output no longer available`); a reply is
// written to a running job and refused by an ended one.
func TestHubJobOutputViewLikeClaudeCode(t *testing.T) {
	f := newFixture(t)
	term := f.open(normal, "agents")
	term.WaitFor(hubPlaceholder)
	term.WaitFor("nothing running")

	// A job that waits for input: three-word label, under Working.
	term.Type("!read x; echo got $x; sleep 60")
	term.Send(harness.KeyEnter)
	s := term.WaitFor(harness.All("1 working", "read x; echo…"))
	if row := rowWith(s, "read x; echo…"); !strings.HasPrefix(row, "❯ ") || strings.Contains(row, "! read") {
		t.Fatalf("the job row %q:\n%s", row, s.Framed())
	}
	// Enter: the output view, the whole screen.
	term.Send(harness.KeyEnter)
	term.WaitFor(func(s harness.Screen) bool { return !s.Contains("Working") && !s.Contains(hubPlaceholder) })
	term.Type("hello")
	term.Send(harness.KeyEnter)
	s = term.WaitFor("got hello")
	if s.Contains("Working") || s.Contains("for shortcuts") || !strings.HasPrefix(strings.TrimLeft(s.String(), "\n"), "hello\ngot hello") {
		t.Fatalf("the output view:\n%s", s.Framed())
	}
	term.Checkpoint("hub-job-output-running")
	// Ctrl+C interrupts the job: back in the list, stopped.
	term.Send(harness.Ctrl('c'))
	s = term.WaitFor(harness.All("That session was stopped", "1 completed"))
	if row := rowWith(s, "read x; echo…"); !strings.HasPrefix(row, "❯ ∙") || !strings.Contains(row, " stopped ") {
		t.Fatalf("the stopped job row %q:\n%s", row, s.Framed())
	}
	lines := strings.Split(strings.TrimRight(s.String(), "\n"), "\n")
	if last := lines[len(lines)-1]; strings.TrimSpace(last) != "That session was stopped" {
		t.Fatalf("the notice does not stand in the footer's row: %q\n%s", last, s.Framed())
	}
	term.Checkpoint("hub-job-stopped-from-view")
	// A stopped job's output is gone.
	term.Send(harness.KeyEnter)
	s = term.WaitFor("Output no longer available — this shell command has exited")
	if !s.Contains(hubPlaceholder) {
		t.Fatalf("a stopped job opened a view:\n%s", s.Framed())
	}
	// ... and so answers a reply.
	term.Send(harness.KeySpace)
	term.WaitFor("❯ reply")
	term.Type("again")
	term.Send(harness.KeyEnter)
	s = term.WaitFor(harness.All("│ ❯ again", "│ Output no longer available — this shell command has exited"))
	term.Send(harness.KeyEsc)
	term.WaitFor(hubPlaceholder)

	// A finished job: its output and Claude Code's end line; Ctrl+Z.
	term.Type("!echo a1; echo a2")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("❯ ∙ echo a1; echo…", "2 completed"))
	term.Send(harness.KeyEnter)
	s = term.WaitFor("— done · ctrl+z to return —")
	if !strings.HasPrefix(strings.TrimLeft(s.String(), "\n"), "a1\na2\n\n— done · ctrl+z to return —") || s.Contains("Completed") {
		t.Fatalf("a finished job's output:\n%s", s.Framed())
	}
	term.Checkpoint("hub-job-output-done")
	term.Type("x") // only Ctrl+Z acts
	term.Send(harness.Ctrl('z'))
	s = term.WaitFor(harness.All(hubPlaceholder, "enter to return"))
	if row := rowWith(s, "echo a1; echo…"); !strings.HasPrefix(row, "❯ ∙") || !strings.Contains(row, " a2 ") {
		t.Fatalf("back in the list %q:\n%s", row, s.Framed())
	}
	// A reply to it is refused; the text stays.
	term.Send(harness.KeySpace)
	s = term.WaitFor("❯ reply")
	if !s.Contains("│ a2 ") || s.Contains("echo a1; echo… ·") {
		t.Fatalf("a job's peek is not its line:\n%s", s.Framed())
	}
	term.Type("what did this print")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("│ ❯ what did this print", "│ That session isn't running — restart it first", "enter to send · esc to close"))
	term.Checkpoint("hub-job-reply-refused")
	term.Send(harness.KeyEsc)
	term.WaitFor(hubPlaceholder)

	// A reply to a running job is its input.
	term.Type("!read y; echo twice $y $y; sleep 60")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("1 working", "read y; echo…"))
	term.Send(harness.KeySpace)
	term.WaitFor("❯ reply")
	term.Type("abc")
	term.Send(harness.KeyEnter)
	s = term.WaitFor(func(s harness.Screen) bool { return strings.Contains(rowWith(s, "read y; echo…"), "twice abc abc") })
	if !s.Contains("│ twice abc abc") {
		t.Fatalf("the peek after the reply:\n%s", s.Framed())
	}
	term.Send(harness.KeyEsc)
	// The peek is closed before the next key: Esc and a key in one read
	// are alt+key to a terminal program (seen with tmux on a busy machine,
	// where Esc is a bare 0x1b: the peek stayed open and nothing stopped).
	term.WaitFor(hubPlaceholder)
	term.Send(harness.Ctrl('x')) // stop it
	term.WaitFor("stopped · ctrl+x again to remove")
	term.Send(harness.Ctrl('c'))
	term.Send(harness.Ctrl('c'))
}

// HUB-29, HUB-31, HUB-33 (Claude Code 2.1.337, agents-hub-parity.md §10):
// the session a hub was opened from reads `current session` under Needs
// input with Claude Code's notice until its first prompt; a dispatched
// task reads the first three words of its prompt, then the label the
// model gives it (Claude Code 2.1.354, D354-135); leaving sxh from that hub ends the session that never got a
// prompt.
func TestHubCurrentSessionAndGeneratedTitle(t *testing.T) {
	f := newFixture(t, harness.DaemonOptions{
		Rules:  []harness.Rule{harness.Ask("Bash")},
		Config: map[string]any{"daemon": map[string]any{"agents": map[string]any{"autoName": true}}},
	})
	term := f.start(normal)
	first := f.sessionID()
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	term.WaitFor("❯ ✻ current session")
	// The first frame is drawn from the overview the footer read last,
	// which may still count the harness's readiness client (`● 1`, and
	// no `and end it`, since that client would keep the session). The
	// overview the view asks for on opening corrects both.
	s := term.WaitFor("Your session moved to the background · enter to open · esc to return · ctrl+c twice to exit and end it")
	for _, want := range []string{
		"1 awaiting input", "  Needs input", "enter to return · space to reply",
	} {
		if !s.Contains(want) {
			t.Fatalf("no %q:\n%s", want, s.Framed())
		}
	}
	if s.Contains("left ") && s.Contains("enter returns") {
		t.Fatalf("the old line shows:\n%s", s.Framed())
	}
	term.Checkpoint("hub-current-session")

	// A dispatched task: three words of the prompt, then the
	// lowercase label the model gives a background session.
	term.Type("e2e hello from the hub")
	term.Send(harness.KeyEnter)
	sawLabel := false
	s = term.WaitFor(func(s harness.Screen) bool {
		if s.Contains("e2e hello from…") {
			sawLabel = true
		}
		// The name can come one overview before the turn's answer.
		return s.Contains("✻ greeting check") &&
			strings.Contains(rowWith(s, "greeting check"), "Hello from the scripted fake provider.")
	})
	if !sawLabel {
		t.Logf("the turn was named before a frame showed the three-word label")
	}
	if s.Contains("e2e hello from…") {
		t.Fatalf("the three-word label stays:\n%s", s.Framed())
	}
	var named map[string]any
	for _, ss := range f.sessions() {
		if ss["name"] == "greeting check" {
			named = ss
		}
	}
	if md, _ := named["metadata"].(map[string]any); named == nil || md["name_source"] != "auto" {
		t.Fatalf("the generated name is not in sxh-daemon: %v", f.sessions())
	}
	term.Checkpoint("hub-generated-title")

	// Ctrl+C twice: the session that never got a prompt is ended.
	term.Send(harness.Ctrl('c'))
	term.Send(harness.Ctrl('c'))
	eventually(t, "the never-prompted session ended", func() bool {
		for _, ss := range f.sessions() {
			if ss["id"] == first {
				return false
			}
		}
		return true
	})
	if n := len(f.sessions()); n != 1 {
		t.Fatalf("%d sessions left, want the dispatched one: %v", n, f.sessions())
	}
}

// HUB-35 (Claude Code 2.1.337, agents-hub-parity.md §10): a `!` job that
// stopped at a prompt (an unfinished line, 2 s of quiet) moves to Needs
// input with a steady ✻ and the prompt as activity; a reply is its input
// and puts it back under Working.
func TestHubJobWaitsForInputLikeClaudeCode(t *testing.T) {
	f := newFixture(t)
	term := f.open(normal, "agents")
	term.WaitFor(hubPlaceholder)
	term.WaitFor("nothing running")

	term.Type("!read -p 'name? ' x; echo got $x; sleep 60")
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.All("1 working", "read -p 'name?…"))
	s := term.WaitFor(harness.All("1 awaiting input", "Needs input"))
	if row := rowWith(s, "read -p 'name?…"); !strings.HasPrefix(row, "❯ ✻ ") || !strings.Contains(row, "  name? ") {
		t.Fatalf("the waiting job row %q:\n%s", row, s.Framed())
	}
	// One session: Claude Code 2.1.341 explains the three sections and
	// draws the row under its own.
	if !rowBetween(s, "read -p 'name?…", "Needs input", "  Working") || !s.Contains("enter to open · space to reply · ctrl+x to remove") {
		t.Fatalf("the waiting job:\n%s", s.Framed())
	}
	term.Checkpoint("hub-job-needs-input")
	// The peek is the prompt; the reply is the job's input.
	term.Send(harness.KeySpace)
	s = term.WaitFor("❯ reply")
	if !s.Contains("│ name? ") {
		t.Fatalf("the peek of a waiting job:\n%s", s.Framed())
	}
	term.Type("bob")
	term.Send(harness.KeyEnter)
	s = term.WaitFor(func(s harness.Screen) bool {
		return s.Contains("1 working") && strings.Contains(rowWith(s, "read -p 'name?…"), "got bob")
	})
	if !rowBetween(s, "read -p 'name?…", "  Working", "  Completed") || s.Contains("awaiting input") {
		t.Fatalf("after the reply:\n%s", s.Framed())
	}
	term.Send(harness.KeyEsc)
	// The peek is closed before the next key: Esc and a key in one read
	// are alt+key to a terminal program (seen with tmux on a busy machine,
	// where Esc is a bare 0x1b: the peek stayed open and nothing stopped).
	term.WaitFor(hubPlaceholder)
	term.Send(harness.Ctrl('x')) // stop it
	term.WaitFor("stopped · ctrl+x again to remove")
	term.Send(harness.Ctrl('c'))
	term.Send(harness.Ctrl('c'))
}
