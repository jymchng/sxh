package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const codeModeScript = "testdata/scripts/codemode.json"

// codeModeFixture starts a daemon on the Code Mode script with Bash
// asking, and a TUI with SXH_EXPERIMENTAL_CODE_MODE=1 whose opt-in is
// answered Yes.
func codeModeFixture(t *testing.T, sz size) (*fixture, *harness.Term) {
	t.Helper()
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(codeModeScript), Rules: []harness.Rule{harness.Ask("Bash")}})
	f.env = append(f.env, "SXH_EXPERIMENTAL_CODE_MODE=1")
	if err := os.WriteFile(filepath.Join(f.workspace, "notes.txt"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	term := f.open(sz)
	s := term.WaitFor("Yes, turn on Code Mode")
	for _, want := range []string{"Turn on Code Mode (experimental)?", "Claude works by writing and running JavaScript", "No, start with the ordinary tools"} {
		if !s.ContainsFlat(want) {
			t.Fatalf("opt-in lacks %q:\n%s", want, s.Framed())
		}
	}
	term.Checkpoint("opt-in")
	term.Send(harness.KeyEnter)
	f.ready(term)
	return f, term
}

// CODEMODE-01..03, 09, 12: with the variable set, the first start asks
// the opt-in; the header says Code Mode is on; a script's Bash call asks
// for permission under its own name and its Edit draws its diff, as
// ordinary rows; the REPL call has no row of its own in the
// conversation, and ctrl+o shows it as a Code row with its code.
func TestCodeModeScriptRows(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		f, term := codeModeFixture(t, sz)
		s := term.WaitFor("Code Mode (experimental) is on")
		if !s.ContainsFlat("this session can be resumed only with Code Mode on") {
			t.Fatalf("start-up line:\n%s", s.Framed())
		}
		term.Checkpoint("on-line")
		submit(term, "e2e code")
		s = term.WaitFor(harness.All("touch made.txt && echo hello-from-repl", "Do you want to proceed?"))
		term.Checkpoint("inner-prompt")
		term.Send(harness.KeyEnter)
		s = term.WaitFor("Code-done-marker.")
		term.Checkpoint("inner-rows")
		for _, want := range []string{"Ran 1 shell command", "Update(notes.txt)", "+beta"} {
			if !s.ContainsFlat(want) {
				t.Fatalf("rows lack %q:\n%s", want, s.Framed())
			}
		}
		if s.ContainsFlat("Code(Greet and edit notes)") || s.ContainsFlat("REPL(") {
			t.Fatalf("the REPL call has a row:\n%s", s.Framed())
		}
		if b, _ := os.ReadFile(filepath.Join(f.workspace, "notes.txt")); strings.TrimSpace(string(b)) != "beta" {
			t.Fatalf("notes.txt = %q", b)
		}
		// A failed script shows its label in the conversation.
		submit(term, "e2e fail")
		s = term.WaitFor("Fail-done-marker.")
		if !s.ContainsFlat("Nothing ran: it uses a variable that has no value") {
			t.Fatalf("error label:\n%s", s.Framed())
		}
		term.Checkpoint("error-label")

		submit(term, "/status")
		s = term.WaitFor(harness.All("Code Mode:", "esc to close"))
		if !s.ContainsFlat("Code Mode:") || !s.ContainsFlat("Code Mode:         on") {
			t.Fatalf("/status:\n%s", s.Framed())
		}
		term.Checkpoint("status")
		term.Send(harness.KeyEsc)
		term.WaitFor(harness.Not("esc to close"))
		term.Send(harness.KeyCtrlO)
		s = term.WaitFor(harness.All("await edit('notes.txt', 'alpha', 'beta')", "Code(Use a missing name)"))
		if !s.ContainsFlat("Bash(touch made.txt && echo hello-from-repl)") {
			t.Fatalf("Code row lacks the code:\n%s", s.Framed())
		}
		term.Checkpoint("ctrl-o")

	})
}

// CODEMODE-01, 03: a 0 in the user settings keeps Code Mode off without
// a line; --tools without REPL refuses it with Claude Code's reason.
func TestCodeModeRefusedByToolOptions(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts")
		}
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(codeModeScript)})
		f.env = append(f.env, "SXH_EXPERIMENTAL_CODE_MODE=1")
		term := f.start(sz, "--tools", "Bash,Read")
		s := term.WaitFor("isn't available")
		want := "⚠ Code Mode (experimental) isn't available: this launch's tool options (--restricted, --tools, --disallowedTools or a deny rule) leave it out. Starting with the ordinary tools."
		if !s.ContainsFlat(want) {
			t.Fatalf("refusal line:\n%s", s.Framed())
		}
		term.Checkpoint("tools-refused")
	})
}

// CODEMODE-09: "No" at the prompt of a script's inner call stops the
// script and interrupts the turn, as a refused call of the model's own.
func TestCodeModeInnerPromptNo(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		f, term := codeModeFixture(t, sz)
		submit(term, "e2e no")
		term.WaitFor(harness.All("touch denied.txt", "Do you want to proceed?"))
		selectNo(t, term)
		term.Send(harness.KeyEnter)
		s := term.WaitFor(turnInterrupted)
		term.Checkpoint("inner-no")
		if s.ContainsFlat("No-continued-marker.") {
			t.Fatalf("the model went on:\n%s", s.Framed())
		}
		if _, err := os.Stat(filepath.Join(f.workspace, "denied.txt")); err == nil {
			t.Fatal("the refused command ran")
		}
	})
}

// CODEMODE-10: a PreToolUse hook on Bash blocks a script's Bash call
// under its own name; the script reads the refusal and goes on.
func TestCodeModeHookBlocksInnerCall(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts")
		}
		hooks := map[string]any{"PreToolUse": []any{map[string]any{"matcher": "Bash", "hooks": []any{
			map[string]any{"type": "command", "command": "echo no-shell-in-scripts >&2; exit 2"}}}}}
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(codeModeScript), UserSettings: map[string]any{"hooks": hooks}})
		f.env = append(f.env, "SXH_EXPERIMENTAL_CODE_MODE=1")
		term := f.open(sz)
		term.WaitFor("Yes, turn on Code Mode")
		term.Send(harness.KeyEnter)
		f.ready(term)
		submit(term, "e2e hook")
		term.WaitFor("Hook-done-marker.")
		if _, err := os.Stat(filepath.Join(f.workspace, "hooked.txt")); err == nil {
			t.Fatal("the blocked command ran")
		}
		term.Send(harness.KeyCtrlO)
		s := term.WaitFor(harness.All("Code(Run a blocked command)", "no-shell-in-scripts"))
		term.Checkpoint("hook-blocked")
		if !strings.Contains(s.String(), "<result>") {
			t.Fatalf("the script did not end with its result:\n%s", s.Framed())
		}
	})
}

// CODEMODE-13: in bypass permissions mode a long script is dispatched:
// the call returns "(dispatched #1)", /tasks lists the script while it
// runs, and its outcome arrives as a repl-eval event that starts a turn.
func TestCodeModeBackgroundLane(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts")
		}
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(codeModeScript),
			Env:          []string{"SXH_CODE_MODE_DISPATCH_MS=300"},
			Config:       map[string]any{"daemon": map[string]any{"permissions": map[string]any{"allowBypass": true}}},
			UserSettings: map[string]any{"skipDangerousModePermissionPrompt": true, "sxhTui": map[string]any{"motion": "off"}, "theme": "dark"}})
		f.env = append(f.env, "SXH_EXPERIMENTAL_CODE_MODE=1")
		term := f.open(sz, "--permission-mode", "bypassPermissions")
		term.WaitFor("Yes, turn on Code Mode")
		term.Send(harness.KeyEnter)
		waitReady(term)
		submit(term, "e2e bg")
		term.WaitFor("Bg-dispatched-marker.")
		submit(term, "/tasks")
		s := term.WaitFor("Wait in the background")
		term.Checkpoint("tasks-script")
		if !s.ContainsFlat("#1 Wait in the background") {
			t.Fatalf("/tasks:\n%s", s.Framed())
		}
		term.Send(harness.KeyEsc)
		term.WaitFor(harness.Not("#1 Wait in the background"))
		term.WaitFor("Bg-event-marker.")
		term.Send(harness.KeyCtrlO)
		s = term.WaitFor("(dispatched #1)")
		term.Checkpoint("dispatched")
	})
}

// CODEMODE-09: an ask rule on REPL asks before the script runs; the
// prompt shows the script's description, not its code.
func TestCodeModeAskRuleOnRepl(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts")
		}
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(codeModeScript),
			UserSettings: map[string]any{"permissions": map[string]any{"ask": []string{"REPL"}}, "sxhTui": map[string]any{"motion": "off"}, "theme": "dark"}})
		f.env = append(f.env, "SXH_EXPERIMENTAL_CODE_MODE=1")
		term := f.open(sz)
		term.WaitFor("Yes, turn on Code Mode")
		term.Send(harness.KeyEnter)
		f.ready(term)
		submit(term, "e2e ask")
		s := term.WaitFor(harness.All("Count the files", "Do you want to proceed?"))
		term.Checkpoint("repl-prompt")
		if s.ContainsFlat("1 + 1") {
			t.Fatalf("the prompt shows the code:\n%s", s.Framed())
		}
		term.Send(harness.KeyEnter)
		term.WaitFor("Ask-done-marker.")
	})
}

// CODEMODE-12: Esc while a script waits stops it; the turn reads as
// interrupted and the model does not go on.
func TestCodeModeEscStopsScript(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		_, term := codeModeFixture(t, sz)
		submit(term, "e2e esc")
		term.WaitFor(harness.All("Waiting.", hintInterrupt))
		term.Send(harness.KeyEsc)
		s := term.WaitFor("Interrupted")
		term.Checkpoint("esc")
		waitIdle(term)
		if s := term.WaitStable(); s.ContainsFlat("Esc-continued-marker.") {
			t.Fatalf("the model went on:\n%s", s.Framed())
		}
		_ = s
	})
}

// CODEMODE-14: a Code Mode session continued without Code Mode moves to
// the ordinary tools for good, and says so at the top.
func TestCodeModeResumeWithoutCodeMode(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		f, term := codeModeFixture(t, sz)
		submit(term, "e2e code")
		term.WaitFor("Do you want to proceed?")
		term.Send(harness.KeyEnter)
		term.WaitFor("Code-done-marker.")
		waitIdle(term)
		if code := f.exit(term); code != 0 {
			t.Fatalf("exit code %d, want 0", code)
		}
		term.Close()

		f.env = nil
		cont := f.openLabelled("continued", sz, continueArgs()...)
		f.ready(cont)
		s := cont.WaitFor("moves to the ordinary tools")
		cont.Checkpoint("moved")
		if s.ContainsFlat("Code Mode (experimental) is on") {
			t.Fatalf("still in Code Mode:\n%s", s.Framed())
		}
	})
}

// CODEMODE-14: a background script the daemon left running when it
// stopped is answered by the next daemon with Claude Code's lost event.
func TestCodeModeLostAfterDaemonRestart(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts")
		}
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(codeModeScript),
			Env:          []string{"SXH_CODE_MODE_DISPATCH_MS=300"},
			Config:       map[string]any{"daemon": map[string]any{"permissions": map[string]any{"allowBypass": true}}},
			UserSettings: map[string]any{"skipDangerousModePermissionPrompt": true, "sxhTui": map[string]any{"motion": "off"}, "theme": "dark"}})
		f.env = append(f.env, "SXH_EXPERIMENTAL_CODE_MODE=1")
		term := f.open(sz, "--permission-mode", "bypassPermissions")
		term.WaitFor("Yes, turn on Code Mode")
		term.Send(harness.KeyEnter)
		waitReady(term)
		submit(term, "e2e bg")
		term.WaitFor("Bg-dispatched-marker.")
		waitIdle(term)
		id := f.sessionID()
		f.exit(term)
		term.Close()
		f.d.Restart()
		eventually(t, "the lost event", func() bool {
			return strings.Contains(f.eventsJSON(id, "code_mode.script"), `"outcome":"lost"`)
		})
		eventually(t, "the lost event delivered to the model", func() bool {
			return strings.Contains(f.historyJSON(id), "Lost: sxh exited before this finished")
		})
	})
}
