package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// D345-29 (OWN-034): linear mode follows Claude Code's screen-reader
// mode in a real terminal. /diff lists the changed files and says which
// one is read; a numbered prompt refuses a wrong number and Enter alone
// in Claude Code's words; Ctrl+C drops the half-typed line and keeps the
// session, and a second Ctrl+C exits. OWN-048: the slash commands work
// there: "/" lists them, a skill runs as its command turn, /model opens
// its dialog drawn flat and takes a name, /compact compacts, a refused
// command and an unknown one never reach the model.
func TestLinearScreenReaderScenarios(t *testing.T) {
	f := newFixture(t, harness.DaemonOptions{Rules: []harness.Rule{harness.Ask("Bash")}, Provider: harness.FakeScript("testdata/scripts/linear.json")})
	skill := filepath.Join(f.d.Dir, "home", ".sxh", "skills", "greet-reader")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: greet-reader\ndescription: Greet the reader of linear mode.\n---\nGreet the linear reader.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", f.workspace, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(f.workspace, "notes.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	term := harness.Open(t, harness.Options{
		Command: harness.Command{
			Path: harness.TUIBinary(t), Args: tuiArgs(f.d, "--linear"),
			Env: tuiEnv(f.d, f.home), Dir: f.workspace,
		},
		Cols: 100, Rows: 40,
	})
	term.WaitFor("[Screen Reader Mode: on via")
	term.WaitFor("/ lists the commands")
	say := func(s string) {
		term.Type(s)
		term.Send(harness.KeyEnter)
	}

	// /diff: the list, the chosen file named before its lines, a wrong
	// number refused, Enter alone closes.
	say("/diff")
	term.WaitFor(harness.All("diff: 1 file changed, +2 -0", "1. notes.txt (new file, +2)", "Enter alone closes the list."))
	say("1")
	term.WaitFor(harness.All("Selected: notes.txt, file 1 of 1, new file, 2 added, 0 removed", "+ one", "+ two"))
	say("4")
	term.WaitFor(`warning: "4" isn't an option. Enter a number between 1 and 1.`)
	say("")
	term.WaitFor("diff: closed")

	// Ctrl+C clears the typed text; the next line is a prompt of its own.
	term.Type("half a tho")
	term.Send(harness.Ctrl('c'))
	term.WaitFor("status: input cleared · press Ctrl+C again to exit")
	// The fake provider asks for the shell only when the prompt starts
	// with "e2e shell": the cleared text is not part of it.
	say("e2e shell")
	term.WaitFor("Permission Required:")
	term.WaitFor("(y or n also work).")
	// The numbered prompt: Enter alone, a wrong number, then yes.
	say("")
	term.WaitFor("warning: Nothing was chosen. Enter a number between 1 and")
	say("9")
	term.WaitFor(`warning: "9" isn't an option. Enter a number between 1 and`)
	say("1")
	term.WaitFor("status: done")
	if out := string(term.Output()); !strings.Contains(out, "sxh-e2e-shell-ok") {
		t.Fatalf("the approved command did not run:\n%s", term.Screen().Framed())
	}

	// The slash commands (OWN-048). The "/" list is longer than the
	// screen: the output stream is searched.
	seen := func(want ...string) {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for {
			out, missing := string(term.Output()), ""
			for _, w := range want {
				if !strings.Contains(out, w) {
					missing = w
					break
				}
			}
			if missing == "" {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing %q in the output:\n%s", missing, term.Screen().Framed())
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	say("/")
	seen("Built-in commands:", "/compact <optional custom summarization instructions>", "/greet-reader - Greet the reader of linear mode.")
	say("/greet-reader")
	// Replies are read as "claude: …" (Claude Code 2.1.351, captures
	// cc-2.1.351/r3-tui 01).
	seen("you: /greet-reader", "claude: Linear-skill-answered.")
	term.WaitFor(func(s harness.Screen) bool { return strings.Count(string(term.Output()), "status: done") >= 2 })
	say("/model")
	seen("dialog: /model", "Escape then Enter to go back or close.")
	term.Send(harness.KeyEsc)
	term.Send(harness.KeyEnter)
	seen("notice: dialog closed")
	say("/model default")
	seen("you: /model default")
	say("/compact")
	seen("status: conversation compacted", "you: /compact")
	say("/hub")
	seen("notice: /hub isn't available in linear mode")
	say("/frobnicate")
	seen("notice: Unknown command: /frobnicate")
	if out := string(term.Output()); strings.Contains(out, "you: /frobnicate") || strings.Contains(out, "you: /hub") {
		t.Fatalf("a refused command reached the conversation:\n%s", term.Screen().Framed())
	}

	// Twice within two seconds exits.
	// (One at a time: two interrupts that arrive together are one signal.)
	term.Send(harness.Ctrl('c'))
	// The earlier "input cleared" may have scrolled off: count in the output.
	term.WaitFor(func(harness.Screen) bool { return strings.Count(string(term.Output()), "status: input cleared") >= 2 })
	term.Send(harness.Ctrl('c'))
	if term.Backend() == "tmux" {
		// The harness's wrapper shell is in the terminal's foreground
		// group: Ctrl+C ends it before it records the exit code. The exit
		// line is the proof there.
		deadline := time.Now().Add(40 * time.Second)
		for !strings.Contains(string(term.Output()), " --resume ses_") {
			if time.Now().After(deadline) {
				t.Fatalf("no exit line after the second Ctrl+C:\n%s", term.Screen().Framed())
			}
			time.Sleep(100 * time.Millisecond)
		}
		return
	}
	if code := term.WaitExit(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
}
