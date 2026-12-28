package application

import (
	"strings"
	"testing"
)

func TestNarrowModeNeverWidens(t *testing.T) {
	accepted := []string{"default", "acceptEdits", "plan", "dontAsk", "bypassPermissions"}
	cases := []struct {
		parent, def, want string
		note              bool
	}{
		{"", "", "default", false},
		{"default", "plan", "plan", false},
		{"acceptEdits", "plan", "plan", false},
		{"acceptEdits", "default", "default", false},
		{"default", "dontAsk", "dontAsk", false},
		{"bypassPermissions", "acceptEdits", "acceptEdits", false},
		{"plan", "default", "plan", true},                 // widening refused
		{"plan", "dontAsk", "plan", true},                 // plan stays narrowest
		{"default", "bypassPermissions", "default", true}, // widening refused
		{"dontAsk", "acceptEdits", "dontAsk", true},       // widening refused
		{"default", "unknown", "default", true},           // unsupported mode
		{"bypassPermissions", "bypassPermissions", "bypassPermissions", false},
	}
	for _, c := range cases {
		got, note := narrowMode(c.parent, c.def, accepted)
		if got != c.want || (note != "") != c.note {
			t.Errorf("narrowMode(%q, %q) = %q, %q; want %q, note=%v", c.parent, c.def, got, note, c.want, c.note)
		}
	}
}

// Claude Code 2.1.351 (parity teams.tui): a teammate's message is
// titled from on one line.
func TestTeammateMessageTitleOneLine(t *testing.T) {
	in := "Another Claude session sent a message:\n<teammate-message teammate_id=\"mate\">\n{\"type\":\"idle_notification\"}\n</teammate-message>\n\nThis came from another Claude session."
	want := "Another Claude session sent a message: <teammate-message teammate_id=\"mate\"> {\"type\":\"idle_notification\"} </teammate-message> This came from another Claude session."
	if got := titleOneLine(in); got != want {
		t.Fatalf("got %q", got)
	}
}

// Claude Code 2.1.358 (live, tests/parity/told/auto-agent-files): a
// subagent whose tools hold "*" gets every tool, and `Bash(echo *)`
// grants Bash.
func TestAgentToolNames(t *testing.T) {
	for raw, want := range map[string]string{
		"Read,Bash(echo *),NoSuchTool":   "Read Bash NoSuchTool",
		"Read,Agent,Agent(a, b),Write":   "Read Agent Write",
		"":                               "",
		"Read, Read":                     "Read",
		"Agent(worker, researcher),Bash": "Agent Bash",
	} {
		names, all := agentToolNames(raw)
		if all || strings.Join(names, " ") != want {
			t.Errorf("%q: %v all=%v, want %q", raw, names, all, want)
		}
	}
	if names, all := agentToolNames("*"); !all || names != nil {
		t.Errorf("star: %v %v", names, all)
	}
	if _, all := agentToolNames("Read,*"); !all {
		t.Error("a list holding * grants every tool")
	}
}

// A tool a subagent's definition leaves out (2.1.358, live).
func TestAgentLeavesOut(t *testing.T) {
	dis := map[string]string{ConfigAgentDisallowedTools: "Bash,Write"}
	only := map[string]string{ConfigAgentTools: "Read,Bash(echo *)"}
	star := map[string]string{ConfigAgentTools: "*"}
	for _, c := range []struct {
		cfg  map[string]string
		name string
		want bool
	}{{dis, "Bash", true}, {dis, "Read", false}, {only, "Bash", false}, {only, "Write", true}, {star, "Write", false}, {nil, "Bash", false}} {
		if got := agentLeavesOut(c.cfg, c.name); got != c.want {
			t.Errorf("%v %s: %v", c.cfg, c.name, got)
		}
	}
}

// --tools or --allowedTools naming a task list tool offers them
// (Claude Code 2.1.358, live, tests/parity/told/auto-tasklist).
func TestLaunchNamesTodoTool(t *testing.T) {
	for _, c := range []struct {
		cfg  map[string]string
		want bool
	}{
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["Bash","TaskCreate"]}`}, true},
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["Bash(ls *)"],"deny":["TaskCreate"]}`}, false},
		{map[string]string{ConfigTools: "Bash,TodoWrite"}, true},
		{map[string]string{ConfigTools: "default"}, false},
		{nil, false},
	} {
		if got := launchNamesTodoTool(c.cfg); got != c.want {
			t.Errorf("%v: %v", c.cfg, got)
		}
	}
}

// agent({schema}) with a root that is no object is refused before the
// subagent starts (Claude Code 2.1.358, live).
func TestWorkflowSchemaProblem(t *testing.T) {
	if why := workflowSchemaProblem([]byte(`{"type":"object","properties":{"n":{"type":"number"}}}`)); why != "" {
		t.Errorf("object root: %s", why)
	}
	for _, s := range []string{`{"type":"string"}`, `{"type":"array","items":{}}`, `{}`, `{"type":["object","null"]}`} {
		why := workflowSchemaProblem([]byte(s))
		if !strings.HasPrefix(why, "agent({schema}) received an unusable JSON Schema — the API only accepts an object-rooted tool input schema") ||
			!strings.HasSuffix(why, "The subagent was not started — fix the schema and call agent() again.") {
			t.Errorf("%s: %q", s, why)
		}
	}
}
