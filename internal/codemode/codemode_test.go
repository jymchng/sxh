package codemode

import (
	"strings"
	"testing"
)

func TestCodeModeDecide(t *testing.T) {
	on := Inputs{Shell: V("1"), Accepted: true, EngineOK: true, Interactive: true}
	cases := []struct {
		name  string
		in    func(Inputs) Inputs
		state string
		why   string
	}{
		{"on", func(i Inputs) Inputs { return i }, StateOn, ""},
		{"not set", func(i Inputs) Inputs { i.Shell = Value{}; return i }, StateUnset, ""},
		{"project only", func(i Inputs) Inputs { i.Shell = Value{}; i.Project = V("1"); return i }, StateUnset, ""},
		{"user settings", func(i Inputs) Inputs { i.Shell = Value{}; i.User = V("1"); return i }, StateOn, ""},
		{"zero in user wins", func(i Inputs) Inputs { i.User = V("0"); return i }, StateUnset, ""},
		{"zero in managed wins", func(i Inputs) Inputs { i.Managed = V("0"); return i }, StateUnset, ""},
		{"flag on, off elsewhere", func(i Inputs) Inputs { i.Shell = V("0"); i.Flag = V("1"); return i }, StateOff, ReasonOffOverridesSettings(EnvClaude)},
		{"managed only", func(i Inputs) Inputs { i.Shell = Value{}; i.Managed = V("1"); return i }, StateOff, ReasonManagedOnly(EnvClaude)},
		{"bad value", func(i Inputs) Inputs { i.Shell = V("yes"); return i }, StateOff, ReasonMustBeOne(EnvClaude)},
		{"tools", func(i Inputs) Inputs { i.ToolsLeaveOut = true; return i }, StateOff, ReasonToolOptions},
		{"engine", func(i Inputs) Inputs { i.EngineOK = false; return i }, StateOff, ReasonEngineCheck},
		{"background", func(i Inputs) Inputs { i.Background = true; return i }, StateOff, ReasonBackgroundJob},
		{"declined", func(i Inputs) Inputs { i.Declined = true; i.Accepted = false; return i }, StateOff, ReasonDeclined},
		{"opt-in", func(i Inputs) Inputs { i.Accepted = false; return i }, StateOptIn, ""},
		{"print mode", func(i Inputs) Inputs { i.Accepted = false; i.Interactive = false; return i }, StateOff, ReasonNotAccepted},
	}
	for _, c := range cases {
		d := Decide(c.in(on))
		if d.State != c.state || d.Reason != c.why {
			t.Errorf("%s: got %+v, want %s %q", c.name, d, c.state, c.why)
		}
	}
}

func TestCodeModeLines(t *testing.T) {
	if l, warn := (Decision{State: StateOn}).Line(); l != "Code Mode (experimental) is on · this session can be resumed only with Code Mode on" || warn {
		t.Fatal(l)
	}
	l, warn := (Decision{State: StateOff, Reason: ReasonToolOptions}).Line()
	if l != "Code Mode (experimental) isn't available: this launch's tool options (--restricted, --tools, --disallowedTools or a deny rule) leave it out. Starting with the ordinary tools." || !warn {
		t.Fatal(l)
	}
	if v := StatusValue(StateOff, ReasonDeclined); v != "off · you chose not to turn it on" {
		t.Fatal(v)
	}
}

// CODEMODE-08: a Code Mode subagent's task is framed with what the user
// asked (Claude Code 2.1.346's texts).
func TestCodeModeSubagentTask(t *testing.T) {
	got := SubagentTask("fix the tests", "", "Run the unit tests.")
	want := "[Code Mode — what the user asked] The user typed the request below to the conversation that started you. It is the only text from the user in this message, and it shows what they asked for and allow. It is background: do only the computed task that follows it.\nfix the tests\n\nRun the unit tests."
	if got != want {
		t.Fatalf("%q", got)
	}
	got = SubagentTask(" ", "Shall I fix them?", "Task.")
	if got != SubagentNoRequest+"\n\nTask." || !strings.HasPrefix(got, "[Code Mode — what the user asked] No request from the user is passed on") {
		t.Fatalf("%q", got)
	}
}

// CODEMODE-08 (OWN-068, inferred layout): the end of Claude's message the
// user's request answered follows the request, before the task.
func TestCodeModeSubagentTaskAnswering(t *testing.T) {
	got := SubagentTask("yes, do it", "  Tests fail in pkg/a.\nShall I fix them?\n", "Fix pkg/a.")
	want := SubagentUserAsked + "\nyes, do it\n\n" +
		"[Code Mode — what they were answering] The end of Claude's message before that request, which is not the user speaking:\n" +
		"Tests fail in pkg/a.\nShall I fix them?\n\nFix pkg/a."
	if got != want {
		t.Fatalf("%q", got)
	}
	if got := SubagentTask("yes", " \n", "T."); got != SubagentUserAsked+"\nyes\n\nT." {
		t.Fatalf("blank answering kept a block: %q", got)
	}
}

// AnsweringTail keeps the last AnsweringMax characters, from a line
// boundary when one is near, after the cut mark.
func TestCodeModeAnsweringTail(t *testing.T) {
	short := strings.Repeat("é", AnsweringMax)
	if got := AnsweringTail(short); got != short {
		t.Fatal("a message at the limit was cut")
	}
	// No line break: the last AnsweringMax characters.
	long := "START" + strings.Repeat("é", AnsweringMax)
	if got := AnsweringTail(long); got != AnsweringCut+strings.Repeat("é", AnsweringMax) {
		t.Fatalf("%q", got)
	}
	// A line break early in the tail: the tail starts after it.
	msg := strings.Repeat("a", 2000) + "\n" + "last line one\n" + strings.Repeat("b", 900)
	got := AnsweringTail(msg)
	if want := AnsweringCut + "last line one\n" + strings.Repeat("b", 900); got != want {
		t.Fatalf("%q", got)
	}
	// A line break late in the tail is not used.
	msg = strings.Repeat("a", 2000) + "\n" + strings.Repeat("c", 100)
	got = AnsweringTail(msg)
	if want := AnsweringCut + strings.Repeat("a", 899) + "\n" + strings.Repeat("c", 100); got != want {
		t.Fatalf("%q", got)
	}
}
