package agents_test

import (
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// AGENT-30..33: the Agent tool's model alias maps onto the session's
// provider (its models[].aliases); an alias the provider lacks inherits
// the parent's model; the call's model wins over agents.subagent_model.
func TestAgentModelAliasL3(t *testing.T) {
	h := start(t, func(c *config.Config) {
		p := c.Providers.Registry["fake"]
		p.Models = []config.ModelConfig{{ID: "sxh-fake-1"}, {ID: "fake-big", Aliases: []string{"opus"}}, {ID: "fake-small", Aliases: []string{"haiku"}}}
		c.Providers.Registry["fake"] = p
		c.Agents.SubagentModel = "haiku"
	})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("a1", "Agent", map[string]any{"description": "one", "prompt": "ONE", "model": "opus", "run_in_background": false})),
			calls(toolCall("a2", "Agent", map[string]any{"description": "two", "prompt": "TWO", "model": "sonnet", "run_in_background": false})),
			calls(toolCall("a3", "Agent", map[string]any{"description": "three", "prompt": "THREE", "run_in_background": false})),
			text("done"),
		}},
		{Name: "kids", Match: "^(ONE|TWO|THREE)$", Steps: []fake.ScriptStep{text("ok")}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	var models []string
	for _, env := range h.events(sid, event.SubagentStarted) {
		models = append(models, payload(env)["model"].(string))
	}
	want := []string{"fake-big", "sxh-fake-1", "fake-small"}
	if len(models) != 3 || models[0] != want[0] || models[1] != want[1] || models[2] != want[2] {
		t.Fatalf("models %v, want %v", models, want)
	}
}
