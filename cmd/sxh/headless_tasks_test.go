package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// stream-json carries Claude Code's SDK task messages (2.1.337 schema):
// task_started and background_tasks_changed when a background subagent
// or command starts, task_progress while a subagent works, and
// task_updated, task_notification and background_tasks_changed when it
// ends.
func TestStreamJSONTaskMessages(t *testing.T) {
	link := daemonlink.NewFake()
	s := state.New()
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
	apply := func(typ string, payload any) {
		e := link.Event(typ, payload)
		s.Apply(e)
		r.ccEvent(s, e, "")
	}
	apply("subagent.started", map[string]any{"child_session_id": "ses-c1", "call_id": "call-1", "description": "Review the diff",
		"subagent_type": "general-purpose", "background": true, "depth": 1, "prompt": "review it"})
	apply("subagent.progress", map[string]any{"child_session_id": "ses-c1", "tool": "Read", "tool_use": "u1", "tokens": 1200})
	apply("subagent.progress", map[string]any{"child_session_id": "ses-c1", "tool": "Read", "phase": "responding", "tokens": 1200})
	apply("process.started", map[string]any{"id": "proc-1", "call_id": "call-2", "command": "npm run dev", "status": "running"})
	apply("subagent.completed", map[string]any{"child_session_id": "ses-c1", "call_id": "call-1", "status": "completed", "background": true,
		"duration_ms": 4200, "usage": map[string]any{"input_tokens": 1000, "output_tokens": 200}})
	code := 3
	apply("process.exited", map[string]any{"process_id": "proc-1", "exit_code": code, "reason": "exited", "duration_ms": 900})
	lines := ndjson(t, out.String())
	want := "system/task_started system/background_tasks_changed system/task_progress system/task_started system/background_tasks_changed " +
		"system/task_updated system/task_notification system/background_tasks_changed " +
		"system/task_updated system/task_notification system/background_tasks_changed"
	if got := kinds(lines); got != want {
		t.Fatalf("messages:\n got %s\nwant %s\n%s", got, want, out.String())
	}
	st := lines[0]
	if st["task_id"] != "ses-c1" || st["tool_use_id"] != "call-1" || st["description"] != "Review the diff" || st["subagent_type"] != "general-purpose" ||
		st["is_backgrounded"] != true || st["task_type"] != "local_agent" || st["prompt"] != "review it" || st["spawn_depth"] != 1.0 ||
		st["session_id"] != "ses-1" || st["uuid"] == nil {
		t.Fatalf("task_started: %v", st)
	}
	if tasks := lines[1]["tasks"].([]any); len(tasks) != 1 || tasks[0].(map[string]any)["task_id"] != "ses-c1" || tasks[0].(map[string]any)["task_type"] != "local_agent" {
		t.Fatalf("background_tasks_changed: %v", lines[1])
	}
	pr := lines[2]
	if u := pr["usage"].(map[string]any); pr["last_tool_name"] != "Read" || u["total_tokens"] != 1200.0 || u["tool_uses"] != 1.0 {
		t.Fatalf("task_progress: %v", pr)
	}
	if sh := lines[3]; sh["task_type"] != "local_bash" || sh["description"] != "npm run dev" || sh["task_id"] != "proc-1" || sh["is_backgrounded"] != true {
		t.Fatalf("shell task_started: %v", sh)
	}
	if tasks := lines[4]["tasks"].([]any); len(tasks) != 2 {
		t.Fatalf("two live tasks: %v", lines[4])
	}
	if p := lines[5]["patch"].(map[string]any); lines[5]["task_id"] != "ses-c1" || p["status"] != "completed" || p["end_time"] == nil {
		t.Fatalf("task_updated: %v", lines[5])
	}
	n := lines[6]
	if n["status"] != "completed" || n["summary"] != `Agent "Review the diff" completed` || n["output_file"] != "" || n["tool_use_id"] != "call-1" ||
		n["usage"].(map[string]any)["total_tokens"] != 1200.0 || n["usage"].(map[string]any)["duration_ms"] != 4200.0 {
		t.Fatalf("task_notification: %v", n)
	}
	if p := lines[8]["patch"].(map[string]any); p["status"] != "failed" {
		t.Fatalf("shell task_updated: %v", lines[8])
	}
	if n := lines[9]; n["status"] != "failed" || n["summary"] != `Background command "npm run dev" failed with exit code 3` || n["duration_ms"] != 900.0 {
		t.Fatalf("shell task_notification: %v", n)
	}
	if tasks := lines[10]["tasks"].([]any); len(tasks) != 0 {
		t.Fatalf("no live task left: %v", lines[10])
	}
}

// A subagent's retried model request is Claude Code's tool_progress
// message with subagent_retry.
func TestStreamJSONSubagentRetry(t *testing.T) {
	link := daemonlink.NewFake()
	s := state.New()
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
	e := link.Event("subagent.retry", map[string]any{"child_session_id": "ses-c1", "call_id": "call-1", "subagent_type": "Explore",
		"attempt": 1, "max_retries": 10, "retry_delay_ms": 2000, "error_status": 529, "error_category": "overloaded"})
	s.Apply(e)
	r.ccEvent(s, e, "")
	var msg struct {
		Type, ToolUseID, ToolName, SubagentType string
		Retry                                   struct {
			AgentID    string `json:"agent_id"`
			Attempt    int    `json:"attempt"`
			MaxRetries int    `json:"max_retries"`
			DelayMs    int    `json:"retry_delay_ms"`
			Status     *int   `json:"error_status"`
			Category   string `json:"error_category"`
		} `json:"subagent_retry"`
	}
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &raw); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	_ = json.Unmarshal(out.Bytes(), &msg)
	if string(raw["type"]) != `"tool_progress"` || string(raw["tool_use_id"]) != `"call-1"` || string(raw["tool_name"]) != `"Agent"` ||
		string(raw["parent_tool_use_id"]) != "null" || string(raw["subagent_type"]) != `"Explore"` ||
		msg.Retry.AgentID != "ses-c1" || msg.Retry.Attempt != 1 || msg.Retry.MaxRetries != 10 || msg.Retry.DelayMs != 2000 ||
		msg.Retry.Status == nil || *msg.Retry.Status != 529 || msg.Retry.Category != "overloaded" {
		t.Fatalf("tool_progress: %s", out.String())
	}
}
