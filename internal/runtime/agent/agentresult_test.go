package agent

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// Knowledge 06:146: the totals of a finished subagent are on the Agent
// call's tool_result item, for clients that print Claude Code's
// tool_use_result.
func TestToolResultItemCarriesAgentTotals(t *testing.T) {
	res := tools.Result{Output: "done", Data: map[string]any{
		"total_tokens": int64(900), "total_tool_use_count": 5, "total_duration_ms": int64(4100), "resolved_model": "m",
		"tools_used": []string{"Bash"}, "tool_stats": map[string]int{"bashCount": 5}, "usage": map[string]any{"x": 1},
	}}
	it, err := toolResultItem(TurnRequest{SessionID: "ses_1", TurnID: "turn_1"}, "c1", "done", res, nil)
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := json.Unmarshal(it.Content, &c); err != nil {
		t.Fatal(err)
	}
	for _, k := range agentResultKeys {
		if _, ok := c[k]; ok != (k != "models_used" && k != "web_fetch") {
			t.Errorf("%s: present %v in %s", k, ok, it.Content)
		}
	}
	// The web-fetch agent's data reaches the item too.
	res.Data = map[string]any{"web_fetch": map[string]any{"pages": 2, "not_fetched": 0, "bytes": 100}}
	it, err = toolResultItem(TurnRequest{SessionID: "ses_1", TurnID: "turn_1"}, "c2", "done", res, nil)
	if err != nil {
		t.Fatal(err)
	}
	var w map[string]any
	if json.Unmarshal(it.Content, &w) != nil || w["web_fetch"] == nil {
		t.Errorf("web_fetch not copied: %s", it.Content)
	}
	if _, ok := c["usage"]; ok {
		t.Errorf("other data is not copied: %s", it.Content)
	}
}
