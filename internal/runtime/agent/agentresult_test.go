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

// A Workflow call's result names the size guideline the run started
// under, for the row `· medium size (/config)` (Claude Code 2.1.358).
func TestToolResultItemCarriesWorkflowSize(t *testing.T) {
	res := tools.Result{Output: "Workflow launched", Data: map[string]any{"task_id": "w1", "size_guideline": "medium", "size_default": true}}
	it, err := toolResultItem(TurnRequest{SessionID: "ses_1", TurnID: "turn_1"}, "c1", res.Output, res, nil)
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if json.Unmarshal(it.Content, &c) != nil || c["size_guideline"] != "medium" || c["size_default"] != true {
		t.Errorf("content: %s", it.Content)
	}
}

// The cron tools' results carry what their rows are drawn from
// (Claude Code 2.1.358, live: `⎿  Scheduled 06d1886f (* * * * *, next
// run 2:07 AM)`); other tools' data stays out.
func TestToolResultItemCarriesCronRows(t *testing.T) {
	content := func(data map[string]any) map[string]any {
		it, err := toolResultItem(TurnRequest{SessionID: "ses_1", TurnID: "turn_1"}, "c1", "out", tools.Result{Output: "out", Data: data}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var c map[string]any
		if err := json.Unmarshal(it.Content, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	d, _ := content(map[string]any{"id": "ab12", "cron": "* * * * *", "human_schedule": "* * * * *", "recurring": false, "durable": false, "next_run_at": "2026-12-29T02:07:00Z", "maxAgeMs": 5})["data"].(map[string]any)
	if d["id"] != "ab12" || d["human_schedule"] != "* * * * *" || d["next_run_at"] != "2026-12-29T02:07:00Z" || d["maxAgeMs"] != nil {
		t.Errorf("CronCreate: %v", d)
	}
	d, _ = content(map[string]any{"jobs": []any{map[string]any{"id": "ab12"}}})["data"].(map[string]any)
	if jobs, _ := d["jobs"].([]any); len(jobs) != 1 {
		t.Errorf("CronList: %v", d)
	}
	if c := content(map[string]any{"id": "ab12", "secret": "x"}); c["data"] != nil {
		t.Errorf("other data copied: %v", c)
	}
}

// OWN-122: what Grep and Glob counted and what an Edit or Write found
// are on the tool_result item (features tool_result_search and
// tool_result_file_change), for clients that print Claude Code's
// tool_use_result; other keys of the tool's data stay out.
func TestToolResultItemCarriesSearchAndFileChange(t *testing.T) {
	res := tools.Result{Output: "x", Data: map[string]any{
		"search": map[string]any{"mode": "content", "count": 2}, "file_change": map[string]any{"unseen": true}, "count": 2,
	}}
	it, err := toolResultItem(TurnRequest{SessionID: "ses_1", TurnID: "turn_1"}, "c1", "x", res, nil)
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := json.Unmarshal(it.Content, &c); err != nil {
		t.Fatal(err)
	}
	if c["search"] == nil || c["file_change"] == nil || c["count"] != nil {
		t.Errorf("content: %s", it.Content)
	}
}

// A call refused before it ran says so on its tool_result item
// (docs/protocol/turns.md, `refused`): by the permission check, or by a
// PreToolUse hook. A call that ran and failed does not.
func TestToolResultItemSaysRefused(t *testing.T) {
	for _, c := range []struct {
		res  tools.Result
		want any
	}{
		{tools.Result{Output: "no", IsError: true, NotRun: true, Data: map[string]any{tools.DataRefused: tools.RefusedByPermission}}, "permission"},
		{tools.Result{Output: "no", IsError: true, Data: map[string]any{"blocked_by": "hook"}}, "hook"},
		{tools.Result{Output: "Exit code 1", IsError: true}, nil},
		{tools.Result{Output: "fine", Data: map[string]any{"blocked_by": "hook"}}, nil},
	} {
		it, err := toolResultItem(TurnRequest{SessionID: "ses_1", TurnID: "turn_1"}, "c1", c.res.Output, c.res, nil)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(it.Content, &m); err != nil {
			t.Fatal(err)
		}
		if m["refused"] != c.want {
			t.Errorf("%+v: refused %v, want %v in %s", c.res, m["refused"], c.want, it.Content)
		}
	}
}
