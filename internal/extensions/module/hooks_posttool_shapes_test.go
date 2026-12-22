package extmodule

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// TestToolResponseShapes: PostToolUse's tool_response for Skill,
// ScheduleWakeup and AskUserQuestion is Claude Code's result object
// (2.1.337 bundle: Skill {success, commandName}, ScheduleWakeup
// {scheduledFor, clampedDelaySeconds, wasClamped}, AskUserQuestion
// {questions, answers, annotations, afkTimeoutMs?}).
func TestToolResponseShapes(t *testing.T) {
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	cases := []struct {
		name, input string
		res         tools.Result
		want        string
	}{
		{"Skill", `{"skill":"my-skill"}`, tools.Result{Output: "Launching skill: my-skill", Data: map[string]any{"name": "my-skill"}},
			`{"commandName":"my-skill","success":true}`},
		{"Skill", `{"skill":"/review"}`, tools.Result{Output: "done", Data: map[string]any{"name": "review", "context": "fork", "child_session_id": "c1"}},
			`{"agentId":"c1","commandName":"review","result":"done","status":"forked","success":true}`},
		{"ScheduleWakeup", `{"delaySeconds":30,"reason":"r","prompt":"p"}`, tools.Result{Output: "Next wakeup…",
			Data: map[string]any{"scheduledFor": int64(1700000000000), "clampedDelaySeconds": int64(60), "wasClamped": true, "schedule_id": "x"}},
			`{"clampedDelaySeconds":60,"endsTurnWhenAlone":false,"scheduledFor":1700000000000,"wasClamped":true}`},
		{"ScheduleWakeup", `{"stop":true}`, tools.Result{Output: "Loop stopped",
			Data: map[string]any{"scheduledFor": int64(0), "clampedDelaySeconds": int64(0), "wasClamped": false, "stopped": true, "cancelledWakeups": 2}},
			`{"cancelledWakeups":2,"clampedDelaySeconds":0,"scheduledFor":0,"stopped":true,"wasClamped":false}`},
		{"AskUserQuestion", `{"questions":[{"question":"Q?"}]}`, tools.Result{Output: "x",
			Data: map[string]any{"answers": json.RawMessage(`{"answers":{"Q?":"Red"}}`), "afk_timeout_ms": int64(15000)}},
			`{"afkTimeoutMs":15000,"annotations":{},"answers":{"Q?":"Red"},"questions":[{"question":"Q?"}]}`},
	}
	for _, c := range cases {
		res := c.res
		got := js(toolResponse(&agent.ToolCallInfo{Name: c.name, Input: json.RawMessage(c.input)}, &res))
		if got != c.want {
			t.Errorf("%s %s:\n got %s\nwant %s", c.name, c.input, got, c.want)
		}
	}
}
