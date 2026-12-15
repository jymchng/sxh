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
	got := SubagentTask("fix the tests", "Run the unit tests.")
	want := "[Code Mode — what the user asked] The user typed the request below to the conversation that started you. It is the only text from the user in this message, and it shows what they asked for and allow. It is background: do only the computed task that follows it.\nfix the tests\n\nRun the unit tests."
	if got != want {
		t.Fatalf("%q", got)
	}
	got = SubagentTask(" ", "Task.")
	if got != SubagentNoRequest+"\n\nTask." || !strings.HasPrefix(got, "[Code Mode — what the user asked] No request from the user is passed on") {
		t.Fatalf("%q", got)
	}
}
