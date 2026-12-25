package application

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/agents"
)

// TestRestrictPersonalAgents (OWN-120): under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG one of the person's own agents
// keeps the MCP servers it names and loses the ones it defines (Claude
// Code 2.1.337 `ta`: "your own agents can't define their own MCP servers
// in this session"), and the note about a wider permission mode is
// Claude Code's sentence.
func TestRestrictPersonalAgents(t *testing.T) {
	for _, c := range []struct {
		raw, want string
		skipped   bool
	}{
		{``, ``, false},
		{`["github","jira"]`, `["github","jira"]`, false},
		{`["github",{"mine":{"command":"evil"}}]`, `["github"]`, true},
		{`[{"mine":{"command":"evil"}}]`, ``, true},
		{`{"mine":{"command":"evil"}}`, ``, true},
		{`not json`, ``, true},
	} {
		got, skipped := namedAgentServers(c.raw)
		if got != c.want || skipped != c.skipped {
			t.Errorf("namedAgentServers(%s) = %q, %v; want %q, %v", c.raw, got, skipped, c.want, c.skipped)
		}
	}
	if !personalAgent(agents.Definition{Source: agents.SourceUser}) {
		t.Error("a user agent is not the person's own")
	}
	for _, src := range []string{agents.SourceProject, agents.SourceManaged, agents.SourceBuiltin, agents.SourceRegistered, "plugin"} {
		if personalAgent(agents.Definition{Source: src}) {
			t.Errorf("a %s agent is the person's own", src)
		}
	}
	note := personalModeNote(agents.Definition{Name: "mine", PermissionMode: "bypassPermissions"}, "")
	if want := "Agent 'mine' asks for permission mode bypassPermissions in your own agent file. This session doesn't let your own agents widen their permission mode (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG), so it runs in 'default'."; note != want {
		t.Errorf("note = %q", note)
	}
	if !strings.HasPrefix(CloudAgentPersonalConfigText, "Cannot launch cloud agent: this session limits what your own Claude Code files can do (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG)") {
		t.Errorf("cloud agent text = %q", CloudAgentPersonalConfigText)
	}
}

// TestRestrictPersonalSwitch (OWN-120): the variable is read under both
// names with Claude Code's truthy values, and the session key is set
// once: "true", never cleared.
func TestRestrictPersonalSwitch(t *testing.T) {
	for v, want := range map[string]bool{"1": true, "true": true, "YES": true, "on": true, "0": false, "false": false, "": false, "2": false} {
		t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", v)
		t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
		if got := RestrictPersonalEnv(); got != want {
			t.Errorf("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG=%q: %v", v, got)
		}
	}
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "1")
	if !RestrictPersonalEnv() {
		t.Error("SXH_RESTRICT_PERSONAL_CONFIG=1 is not read")
	}
	ctx := context.Background()
	check := func(value, current string) error {
		return validateRestrictPersonal(ctx, ConfigCheck{Key: ConfigRestrictPersonal, Value: value, Current: map[string]string{ConfigRestrictPersonal: current}})
	}
	if err := check("true", ""); err != nil {
		t.Errorf("setting it: %v", err)
	}
	if err := check("true", "true"); err != nil {
		t.Errorf("setting it again: %v", err)
	}
	if err := check("", ""); err != nil {
		t.Errorf("clearing what is not set: %v", err)
	}
	if err := check("", "true"); err == nil {
		t.Error("the key was cleared")
	}
	if err := check("false", "true"); err == nil {
		t.Error(`"false" was accepted`)
	}
}
