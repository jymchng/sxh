package agents_test

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Knowledge 01:21 (Claude Code 2.1.346, capture cc-2.1.346/roster): the
// tools a built-in subagent is offered inline. Explore and Plan get
// `Bash, Read, Skill, ToolSearch` (and the deferred-tool placeholder the
// Anthropic adapter adds); general-purpose gets `Agent, Bash, Edit,
// Read, Skill, ToolSearch, Write`. Everything else is deferred.
func TestWireToolListOfBuiltinSubagents(t *testing.T) {
	// The test daemon lists every built-in; this test wants the deferral
	// that sxh-daemon has by default.
	h := start(t, func(c *config.Config) { on := true; c.Tools.DeferBuiltins = &on; c.MCP.ToolSearch = "" })
	agent := func(typ string) []byte {
		b, _ := json.Marshal(map[string]any{"description": typ + " run", "prompt": "KID " + typ, "subagent_type": typ, "run_in_background": false})
		return b
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "t1", Name: "Agent", Args: agent("Explore")}),
			calls(fake.ToolCall{ID: "t2", Name: "Agent", Args: agent("Plan")}),
			calls(fake.ToolCall{ID: "t3", Name: "Agent", Args: agent("general-purpose")}),
			calls(fake.ToolCall{ID: "t4", Name: "Agent", Args: []byte(`{"description":"bg","prompt":"BACK","subagent_type":"general-purpose","run_in_background":true}`)}),
			text("done"),
		}},
		{Name: "explore", Match: "^KID Explore", Steps: []fake.ScriptStep{text("explored")}},
		{Name: "plan", Match: "^KID Plan", Steps: []fake.ScriptStep{text("planned")}},
		{Name: "back", Match: "^BACK", Steps: []fake.ScriptStep{text("did it too")}},
		{Name: "general", Match: "^KID general-purpose", Steps: []fake.ScriptStep{text("did it")}},
	}})
	p := h.headlessSession("root", "controller")
	h.waitTurn(p, h.submit(p, "go"), "COMPLETED")
	h.eventually("the background subagent's request", func() bool { return len(h.d.Fake().RequestsFor("back")) > 0 })
	inline := func(rule string) string {
		var names []string
		for _, d := range h.req(rule, 0).Tools {
			if !d.Deferred {
				names = append(names, d.Name)
			}
		}
		sort.Strings(names)
		return strings.Join(names, ", ")
	}
	for rule, want := range map[string]string{
		// In the foreground with ListAgents and ReportFindings since
		// 2.1.353 (captures/cc-2.1.354/print/agent-tools.txt), in the
		// background without.
		"explore": "Bash, ListAgents, Read, ReportFindings, Skill, ToolSearch",
		"plan":    "Bash, ListAgents, Read, ReportFindings, Skill, ToolSearch",
		"general": "Agent, Bash, Edit, ListAgents, Read, ReportFindings, Skill, ToolSearch, Write",
		"back":    "Agent, Bash, Edit, Read, Skill, ToolSearch, Write",
	} {
		if got := inline(rule); got != want {
			t.Errorf("%s: inline tools %q, want %q", rule, got, want)
		}
	}
}
