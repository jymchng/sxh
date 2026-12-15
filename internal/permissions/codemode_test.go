package permissions

import (
	"encoding/json"
	"testing"
)

// CODEMODE-09, 11: the REPL call needs no permission unless a rule
// names it; auto mode has the classifier read the script.
func TestEvaluateRepl(t *testing.T) {
	base := defaultRules()
	ask, deny := defaultRules(), defaultRules()
	ask.Settings = append(ask.Settings, mustParse(t, "REPL", Ask)...)
	deny.Settings = append(deny.Settings, mustParse(t, "REPL", Deny)...)
	for _, c := range []struct {
		name     string
		mode     Mode
		rs       RuleSet
		effect   Effect
		classify bool
	}{
		{"default", ModeDefault, base, Allow, false},
		{"plan", ModePlan, base, Allow, false},
		{"bypass", ModeBypass, base, Allow, false},
		{"auto reviews the script", ModeAuto, base, Ask, true},
		{"ask rule", ModeDefault, ask, Ask, false},
		{"ask rule in auto", ModeAuto, ask, Ask, false},
		{"deny rule", ModeDefault, deny, Deny, false},
	} {
		v := Evaluate(Query{Tool: ReplTool, Resource: "", Effects: shellFx, Mode: c.mode, WorkspaceRoot: "/ws"}, c.rs)
		if v.Effect != c.effect || v.Classify != c.classify {
			t.Errorf("%s: got %s classify=%v (%s), want %s classify=%v", c.name, v.Effect, v.Classify, v.Reason, c.effect, c.classify)
		}
	}
}

// CODEMODE-11: auto mode's review covers an inner call whose input
// values are written out in the code.
func TestWrittenOut(t *testing.T) {
	code := "await Bash({command: 'git commit -m \"fix\"'})\nawait Write({file_path: 'a.txt', content: 'x', n: 3})"
	for _, c := range []struct {
		input string
		want  bool
	}{
		{`{"command":"git commit -m \"fix\""}`, true},
		{`{"file_path":"a.txt","content":"x","n":3}`, true},
		{`{"command":"rm -rf /"}`, false},
		{`{"file_path":"a.txt","content":"computed"}`, false},
	} {
		if got := WrittenOut(code, json.RawMessage(c.input)); got != c.want {
			t.Errorf("WrittenOut(%s) = %v", c.input, got)
		}
	}
	if WrittenOut("Bash({command: \"\\"+"u0072m\"})", json.RawMessage(`{"command":"rm"}`)) {
		t.Error("a \\u escape counts as written out")
	}
}
