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

// HEAD-04: SessionStart hooks are streamed before init without
// --include-hook-events (hook_started, hook_progress, hook_response
// with one hook_id for started and response); other hooks only with it;
// a retried model request is system/api_retry.
func TestStreamJSONHookAndRetryMessages(t *testing.T) {
	link := daemonlink.NewFake()
	for _, include := range []bool{false, true} {
		s := state.New()
		var out bytes.Buffer
		r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1"), hookEvents: include}
		r.cc.newTurn(func() any { return map[string]any{"type": "system", "subtype": "init", "session_id": "ses-1"} })
		for _, e := range []state.Event{
			link.Event("hook.progress", map[string]any{"event": "SessionStart", "state": "running", "index": 1, "total": 1, "status": "running SessionStart hooks"}),
			link.Event("hook.executed", map[string]any{"event": "SessionStart", "command": "echo hi", "exit_code": 0, "stdout": "hi\n"}),
			link.Event("hook.progress", map[string]any{"event": "PreToolUse", "state": "running", "index": 1, "total": 1, "status": "checking", "tool": "Bash"}),
			link.Event("hook.executed", map[string]any{"event": "PreToolUse", "command": "guard", "exit_code": 2, "blocked": true, "stderr": "no", "tool": "Bash"}),
			link.Event("provider.retrying", map[string]any{"attempt": 1, "max_attempts": 10, "delay_ms": 500, "kind": "rate_limit", "status": 429}),
		} {
			s.Apply(e)
			r.ccEvent(s, e, "")
		}
		lines := ndjson(t, out.String())
		want := "system/hook_started system/hook_progress system/hook_response system/init system/api_retry"
		if include {
			want = "system/hook_started system/hook_progress system/hook_response system/init system/hook_started system/hook_progress system/hook_response system/api_retry"
		}
		if got := kinds(lines); got != want {
			t.Fatalf("include=%v: %s\n%s", include, got, out.String())
		}
		started, resp := lines[0], lines[2]
		if started["hook_id"] != resp["hook_id"] || resp["hook_name"] != "SessionStart:startup" || resp["outcome"] != "success" || resp["stdout"] != "hi\n" {
			t.Errorf("SessionStart lines: %v %v", started, resp)
		}
		if lines[1]["output"] != "running SessionStart hooks" || lines[1]["hook_event"] != "SessionStart" || lines[1]["hook_id"] != started["hook_id"] {
			t.Errorf("hook_progress: %v", lines[1])
		}
		retry := lines[len(lines)-1]
		if retry["attempt"] != float64(1) || retry["max_retries"] != float64(10) || retry["retry_delay_ms"] != float64(500) ||
			retry["error_status"] != float64(429) || retry["error"] != "rate_limit" {
			t.Errorf("api_retry: %v", retry)
		}
		if include {
			if r := lines[6]; r["hook_name"] != "PreToolUse:Bash" || r["outcome"] != "error" || r["exit_code"] != float64(2) {
				t.Errorf("PreToolUse response: %v", r)
			}
		}
	}
}
