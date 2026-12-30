package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/handback"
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
	apply("process.exited", map[string]any{"process_id": "proc-1", "exit_code": code, "reason": "exited", "duration_ms": 900, "sandbox_blocked_sites": 2})
	lines := ndjson(t, out.String())
	want := "system/background_tasks_changed system/task_started system/task_progress system/background_tasks_changed system/task_started " +
		"system/task_updated system/task_notification system/background_tasks_changed " +
		"system/task_updated system/task_notification system/background_tasks_changed"
	if got := kinds(lines); got != want {
		t.Fatalf("messages:\n got %s\nwant %s\n%s", got, want, out.String())
	}
	st := lines[1]
	if st["task_id"] != "ses-c1" || st["tool_use_id"] != "call-1" || st["description"] != "Review the diff" || st["subagent_type"] != "general-purpose" ||
		st["is_backgrounded"] != true || st["task_type"] != "local_agent" || st["prompt"] != "review it" || st["spawn_depth"] != 1.0 ||
		st["session_id"] != "ses-1" || st["uuid"] == nil {
		t.Fatalf("task_started: %v", st)
	}
	if tasks := lines[0]["tasks"].([]any); len(tasks) != 1 || tasks[0].(map[string]any)["task_id"] != "ses-c1" || tasks[0].(map[string]any)["task_type"] != "local_agent" {
		t.Fatalf("background_tasks_changed: %v", lines[0])
	}
	pr := lines[2]
	if u := pr["usage"].(map[string]any); pr["last_tool_name"] != "Read" || u["total_tokens"] != 1200.0 || u["tool_uses"] != 1.0 {
		t.Fatalf("task_progress: %v", pr)
	}
	if sh := lines[4]; sh["task_type"] != "local_bash" || sh["description"] != "npm run dev" || sh["task_id"] != "proc-1" || sh["is_backgrounded"] != true {
		t.Fatalf("shell task_started: %v", sh)
	}
	if tasks := lines[3]["tasks"].([]any); len(tasks) != 2 {
		t.Fatalf("two live tasks: %v", lines[3])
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
	if n := lines[9]; n["status"] != "failed" || n["summary"] != `Background command "npm run dev" failed with exit code 3; the sandbox blocked 2 sites` || n["duration_ms"] != 900.0 {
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
// --include-hook-events (hook_started, hook_response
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
			link.Event("provider.retrying", map[string]any{"attempt": 2, "max_attempts": 11, "delay_ms": 500, "kind": "rate_limit", "status": 429}),
		} {
			s.Apply(e)
			r.ccEvent(s, e, "")
		}
		lines := ndjson(t, out.String())
		// No hook_progress for a hook that wrote nothing while it ran
		// (OWN-122, live 2.1.358, oddhooks/payloads).
		want := "system/hook_started system/hook_response system/init system/api_retry"
		if include {
			want = "system/hook_started system/hook_response system/init system/hook_started system/hook_response system/api_retry"
		}
		if got := kinds(lines); got != want {
			t.Fatalf("include=%v: %s\n%s", include, got, out.String())
		}
		started, resp := lines[0], lines[1]
		if started["hook_id"] != resp["hook_id"] || resp["hook_name"] != "SessionStart:startup" || resp["outcome"] != "success" || resp["stdout"] != "hi\n" {
			t.Errorf("SessionStart lines: %v %v", started, resp)
		}
		// Every hook line says when it was written, and two hooks have
		// two ids (OWN-122, live 2.1.358, oddhooks/events-flag).
		if started["written_at"] == nil || resp["written_at"] == nil {
			t.Errorf("hook lines without written_at: %v %v", started, resp)
		}
		if include && lines[3]["hook_id"] == started["hook_id"] {
			t.Errorf("two hooks share the hook_id %v", started["hook_id"])
		}
		retry := lines[len(lines)-1]
		if retry["attempt"] != float64(1) || retry["max_retries"] != float64(10) || retry["retry_delay_ms"] != float64(500) ||
			retry["error_status"] != float64(429) || retry["error"] != "rate_limit" {
			t.Errorf("api_retry: %v", retry)
		}
		if include {
			if r := lines[4]; r["hook_name"] != "PreToolUse:Bash" || r["outcome"] != "error" || r["exit_code"] != float64(2) {
				t.Errorf("PreToolUse response: %v", r)
			}
		}
	}
}

// HEAD (knowledge 06:153, 06:146): an MCP call moved to the background
// is a task of type mcp_task, an agent on a remote daemon one of type
// remote_agent, and the Agent call's tool_use_result carries what the
// session knows of its child.
func TestStreamJSONMCPAndRemoteTasks(t *testing.T) {
	link := daemonlink.NewFake()
	s := state.New()
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
	apply := func(typ string, payload any) {
		e := link.Event(typ, payload)
		s.Apply(e)
		r.ccEvent(s, e, "")
	}
	apply("mcp.task_started", map[string]any{"task_id": "mcpt_1", "server": "slow", "tool": "crunch", "description": "crunch numbers", "call_id": "call-7", "started_at": 1})
	apply("subagent.started", map[string]any{"child_session_id": "ses-r1", "call_id": "call-8", "description": "Port the parser",
		"subagent_type": "general-purpose", "background": true, "depth": 1, "isolation": "remote", "remote": "box"})
	apply("mcp.task_ended", map[string]any{"task_id": "mcpt_1", "status": "failed", "error": "boom"})
	lines := ndjson(t, out.String())
	want := "system/background_tasks_changed system/task_started system/background_tasks_changed system/task_started " +
		"system/task_updated system/task_notification system/background_tasks_changed"
	if got := kinds(lines); got != want {
		t.Fatalf("messages:\n got %s\nwant %s\n%s", got, want, out.String())
	}
	if st := lines[1]; st["task_type"] != "mcp_task" || st["description"] != "slow/crunch" || st["tool_use_id"] != "call-7" || st["task_id"] != "mcpt_1" ||
		st["is_backgrounded"] != nil || st["spawn_depth"] != nil {
		t.Fatalf("mcp task_started: %v", st)
	}
	if tasks := lines[0]["tasks"].([]any); len(tasks) != 1 || tasks[0].(map[string]any)["task_type"] != "mcp_task" {
		t.Fatalf("background_tasks_changed: %v", lines[0])
	}
	tasks0 := lines[0]["tasks"].([]any)[0].(map[string]any)
	if st := lines[3]; st["task_type"] != "remote_agent" || st["description"] != "Port the parser" || st["subagent_type"] != nil || st["spawn_depth"] != nil {
		t.Fatalf("remote task_started: %v", st)
	}
	remote := lines[2]["tasks"].([]any)[1].(map[string]any)
	if remote["task_type"] != "remote_agent" || remote["off_host"] != true || remote["tool_use_id"] != "call-8" {
		t.Fatalf("remote live task: %v", remote)
	}
	// Neither line says why it failed (Claude Code 2.1.358, live, parity
	// run oddend/mcpfail): the model reads it in the notice.
	if p := lines[4]["patch"].(map[string]any); p["status"] != "failed" || p["error"] != nil {
		t.Fatalf("mcp task_updated: %v", lines[4])
	}
	if n := lines[5]; n["status"] != "failed" || n["summary"] != "slow/crunch" || n["mcp_task"].(map[string]any)["end_time"] == nil {
		t.Fatalf("mcp task_notification: %v", n)
	}
	// It began when it became a task, whatever the call took before.
	if at, _ := time.Parse(time.RFC3339Nano, lines[1]["written_at"].(string)); int64(tasks0["start_time"].(float64)) != at.UnixMilli() {
		t.Fatalf("mcp task start_time %v, written at %v", tasks0["start_time"], at.UnixMilli())
	}
	if tasks := lines[6]["tasks"].([]any); len(tasks) != 1 {
		t.Fatalf("one live task left: %v", lines[6])
	}
}

// Claude Code 2.1.354's content of a finished agent's tool_use_result:
// the harness's notes, then the report without its frame; the counts are
// those of the last request (captures cc-2.1.354/subagent-results).
func TestAgentToolUseResultContent(t *testing.T) {
	in := json.RawMessage(`{"description":"Review","prompt":"review it"}`)
	text := handback.Result{Notes: []string{"NOTE: this agent stopped at its 2-turn limit before finishing.\n"}, Tools: []string{"Bash"}, Report: "All\ngood.", Framed: true,
		Trailer: handback.Trailer("ses-c1", "", "", handback.Usage{Tokens: 7, ToolUses: 1, DurationMs: 5}, true)}.Text()
	res := ccToolUseResult("Agent", in, text).(map[string]any)
	ccAgentResult(res, &state.Subagent{ChildID: "ses-c1", Usage: &state.TokenUsage{InputTokens: 1000, OutputTokens: 200},
		LastUsage: &state.TokenUsage{InputTokens: 5, OutputTokens: 2, CacheReadTokens: 40}})
	raw, _ := json.Marshal(res["content"])
	if string(raw) != `[{"text":"NOTE: this agent stopped at its 2-turn limit before finishing.\n","type":"text"},{"text":"All\ngood.","type":"text"}]` {
		t.Errorf("content: %s", raw)
	}
	limit, _ := res["turnLimit"].(map[string]any)
	if res["harnessNoteCount"] != 1 || res["harnessTailCount"] != 0 || len(res["adviceNotes"].([]string)) != 1 || limit["turns"] != 2 ||
		limit["note"] != "NOTE: this agent stopped at its 2-turn limit before finishing." || len(res["harnessSectionHash"].(string)) != 16 {
		t.Errorf("harness keys: %v", res)
	}
	if res["totalTokens"] != int64(47) || res["usage"].(map[string]any)["output_tokens"] != int64(2) {
		t.Errorf("counts: %v", res)
	}
}

func TestAgentToolUseResult(t *testing.T) {
	in := json.RawMessage(`{"description":"Review","prompt":"review it","subagent_type":"Explore"}`)
	res := ccToolUseResult("Agent", in, "All good.\nagentId: ses-c1 (use SendMessage to continue)").(map[string]any)
	ccAgentResult(res, &state.Subagent{ChildID: "ses-c1", Type: "Explore", Model: "claude-x", DurationMs: 4200, ToolUseCount: 3, WorktreeBranch: "worktree-agent-1",
		Usage: &state.TokenUsage{InputTokens: 1000, OutputTokens: 200, ToolCalls: 3}})
	if res["status"] != "completed" || res["agentId"] != "ses-c1" || res["agentType"] != "Explore" || res["resolvedModel"] != "claude-x" ||
		res["totalDurationMs"] != int64(4200) || res["totalTokens"] != int64(1200) || res["totalToolUseCount"] != 3 || res["worktreeBranch"] != "worktree-agent-1" ||
		res["usage"].(map[string]any)["output_tokens"] != int64(200) {
		t.Errorf("completed: %v", res)
	}
	// The run's own totals from the tool_result item win (06:146).
	ccAgentTotals(res, json.RawMessage(`{"call_id":"c1","output":"All good.","total_tokens":900,"total_tool_use_count":5,"total_duration_ms":4100,
		"resolved_model":"claude-y","tools_used":["Bash","Read"],"models_used":["claude-y"],"tool_stats":{"readCount":2,"bashCount":3,"linesAdded":7}}`))
	stats, _ := res["toolStats"].(map[string]any)
	if res["totalTokens"] != int64(900) || res["totalToolUseCount"] != int64(5) || res["totalDurationMs"] != int64(4100) || res["resolvedModel"] != "claude-y" ||
		len(res["toolsUsed"].([]string)) != 2 || res["modelsUsed"] != nil || len(stats) != 7 || stats["readCount"] != int64(2) || stats["bashCount"] != int64(3) ||
		stats["linesAdded"] != int64(7) || stats["otherToolCount"] != int64(0) {
		t.Errorf("totals: %v", res)
	}
	old := map[string]any{"status": "completed"}
	ccAgentTotals(old, json.RawMessage(`{"call_id":"c1","output":"x"}`)) // an older daemon
	if len(old) != 1 {
		t.Errorf("no totals on the item: %v", old)
	}
	launched := ccToolUseResult("Agent", in, "Async agent launched successfully.\nagentId: ses-c2\noutput_file: /x/out").(map[string]any)
	ccAgentResult(launched, &state.Subagent{ChildID: "ses-c2", Type: "Explore", Model: "claude-x", DurationMs: 9})
	// Claude Code 2.1.351: no agentType on the launch object.
	if launched["status"] != "async_launched" || launched["resolvedModel"] != "claude-x" || launched["totalDurationMs"] != nil || launched["agentType"] != nil {
		t.Errorf("async_launched: %v", launched)
	}
	remote := ccToolUseResult("Agent", in, "Remote agent launched. (internal)\ntaskId: ses_9\nsession_url: ws://127.0.0.1:7601/ws#session=ses_9 (session ses_9 on the remote sxh daemon \"box\")\noutput_file: /x/r.output (final results land here)").(map[string]any)
	if remote["status"] != "remote_launched" || remote["taskId"] != "ses_9" || remote["sessionUrl"] != "ws://127.0.0.1:7601/ws#session=ses_9" || remote["prompt"] != "review it" {
		t.Errorf("remote_launched: %v", remote)
	}
}

// Claude Code 2.1.351 (parity harness bgbash, agent and todo
// stream-json runs, 2026-12-17): a Bash call started in the background
// has no stdout in its tool_use_result but backgroundTaskId and
// backgroundOutputPath; the task_notification names the output file the
// start result named (an agent's too); a failed call's tool_use_result
// is its text without the <tool_use_error> wrapper.
func TestCCBackgroundOutputFiles351(t *testing.T) {
	start := "Command running in background with ID: prc_1. Output is being written to: /h/.sxh/procs/prc_1.log. You will be notified when it completes. To check interim output, use Read on that file path."
	res := ccToolUseResult("Bash", json.RawMessage(`{"command":"sleep 3","run_in_background":true}`), start).(map[string]any)
	if res["stdout"] != "" || res["backgroundTaskId"] != "prc_1" || res["backgroundOutputPath"] != "/h/.sxh/procs/prc_1.log" {
		t.Fatalf("background Bash result: %v", res)
	}
	if res := ccToolUseResult("Bash", nil, "hello").(map[string]any); res["stdout"] != "hello" || res["backgroundTaskId"] != nil {
		t.Fatalf("plain Bash result: %v", res)
	}
	if got := toolUseErrorText("<tool_use_error>Error: No such tool available: TodoWrite.</tool_use_error>"); got != "No such tool available: TodoWrite." {
		t.Fatalf("error text %q", got)
	}

	var out bytes.Buffer
	c := newCCOut("ses-1")
	c.initDone = true
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: c}
	c.calls["call-2"] = ccCall{name: "Bash", input: json.RawMessage(`{"command":"sleep 3","run_in_background":true}`)}
	r.ccItem(&state.Item{ID: "itm-2", Type: state.ItemToolResult, Content: json.RawMessage(`{"call_id":"call-2","output":` + strconv.Quote(start) + `}`)}, nil)
	if c.outputFiles["call-2"] != "/h/.sxh/procs/prc_1.log" {
		t.Fatalf("output file of call-2: %v", c.outputFiles)
	}
	// An Agent result: a list of text blocks, as the model is sent it.
	out.Reset()
	c.calls["call-3"] = ccCall{name: "Agent", input: json.RawMessage(`{"description":"d","prompt":"p"}`)}
	r.ccItem(&state.Item{ID: "itm-3", Type: state.ItemToolResult, Content: json.RawMessage(`{"call_id":"call-3","output":"Async agent launched successfully.\nagentId: ses-c2\noutput_file: /x/out"}`)}, nil)
	l := ndjson(t, out.String())[0]
	block := l["message"].(map[string]any)["content"].([]any)[0].(map[string]any)
	if parts, ok := block["content"].([]any); !ok || len(parts) != 1 || parts[0].(map[string]any)["type"] != "text" {
		t.Fatalf("Agent tool_result content: %v", block)
	}
	if c.outputFiles["call-3"] != "/x/out" {
		t.Fatalf("output file of call-3: %v", c.outputFiles)
	}
}

// Claude Code 2.1.351 (parity harness permtool.stream-json,
// 2026-12-17): the tool_result_meta of a call the
// --permission-prompt-tool answered: allowed {accept, user_temporary};
// denied permission-rule {reject, user_reject}; an unreadable answer
// permission-rule {reject, config, reason_type other}.
func TestCCPromptToolMeta351(t *testing.T) {
	link := daemonlink.NewFake()
	s := state.New()
	var out bytes.Buffer
	c := newCCOut("ses-1")
	c.initDone = true
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: c}
	apply := func(typ string, payload any) {
		e := link.Event(typ, payload)
		s.Apply(e)
		r.ccEvent(s, e, "")
	}
	apply("permission.denied", map[string]any{"call_id": "c1", "tool": "Bash", "resolved_by": "tool:mcp__perm__ask", "note": "The parity tool says no."})
	apply("permission.denied", map[string]any{"call_id": "c2", "tool": "Bash", "resolved_by": "tool:mcp__perm__ask",
		"note": "The permission prompt tool returned an invalid permission result. Expected {behavior: 'allow'}"})
	apply("permission.approved", map[string]any{"call_id": "c3", "tool": "Bash", "resolved_by": "tool:mcp__perm__ask"})
	for i, id := range []string{"c1", "c2", "c3"} {
		c.calls[id] = ccCall{name: "Bash", input: json.RawMessage(`{"command":"x"}`)}
		res := map[string]any{"call_id": id, "output": "no", "is_error": id != "c3"}
		b, _ := json.Marshal(res)
		r.ccItem(&state.Item{ID: "itm-" + strconv.Itoa(i), Type: state.ItemToolResult, Content: b}, nil)
	}
	want := []string{
		`[{"id":"c1","non_execution_kind":"permission-rule","permission_decision":{"decision":"reject","source":"user_reject"}}]`,
		`[{"id":"c2","non_execution_kind":"permission-rule","permission_decision":{"decision":"reject","reason_type":"other","source":"config"}}]`,
		`[{"id":"c3","permission_decision":{"decision":"accept","source":"user_temporary"}}]`,
	}
	var got []string
	for _, l := range ndjson(t, out.String()) {
		if m, ok := l["tool_result_meta"]; ok {
			b, _ := json.Marshal(m)
			got = append(got, string(b))
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("metas:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Claude Code 2.1.351 (parity harness longoutput/bash): a Bash output
// saved to a file has the start of the output as stdout (30000
// characters), the file and its size in its tool_use_result.
func TestBashPersistedToolUseResult(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "call_1.txt")
	var all strings.Builder
	for i := 1; all.Len() < 40000; i++ {
		fmt.Fprintf(&all, "%d\n", i)
	}
	if err := os.WriteFile(file, []byte(all.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out := "<persisted-output>\nOutput too large (39.1KB). Full output saved to: " + file + "\n\nPreview (first 2KB):\n1\n2\n...\n</persisted-output>"
	res := ccToolUseResult("Bash", json.RawMessage(`{"command":"seq 9000"}`), out).(map[string]any)
	if res["stdout"] != all.String()[:30000] || res["persistedOutputPath"] != file || res["persistedOutputSize"] != int64(all.Len()) {
		t.Fatalf("result: path %v size %v stdout %d", res["persistedOutputPath"], res["persistedOutputSize"], len(res["stdout"].(string)))
	}
}

// Claude Code 2.1.351 (parity harness files.stream-json): an Edit's
// tool_use_result has the file before the edit and its hunks with 3
// lines of context.
func TestEditToolUseResultPatch(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("beta line\nsecond line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := ccToolUseResult("Edit", json.RawMessage(`{"file_path":"`+file+`","old_string":"alpha","new_string":"beta"}`), "ok").(map[string]any)
	ccEditPatch(res, json.RawMessage(`{"edit":{"path":"`+file+`","hunks":[{"old_start":1,"new_start":1,"old_lines":["alpha line","second line"],"new_lines":["beta line","second line"]}]}}`))
	got, _ := json.Marshal(res["structuredPatch"])
	if res["originalFile"] != "alpha line\nsecond line\n" ||
		string(got) != `[{"lines":["-alpha line","+beta line"," second line"],"newLines":2,"newStart":1,"oldLines":2,"oldStart":1}]` {
		t.Fatalf("originalFile %q, structuredPatch %s", res["originalFile"], got)
	}
	// Two edits far apart: two hunks; the file changed since: nothing.
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, strconv.Itoa(i))
	}
	lines[1], lines[16] = "B", "Q"
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res = map[string]any{"filePath": file}
	ccEditPatch(res, json.RawMessage(`{"edit":{"hunks":[{"old_start":2,"new_start":2,"old_lines":["2"],"new_lines":["B"]},{"old_start":17,"new_start":17,"old_lines":["17"],"new_lines":["Q"]}]}}`))
	p, _ := res["structuredPatch"].([]any)
	if len(p) != 2 || p[0].(map[string]any)["oldStart"] != 1 || p[0].(map[string]any)["oldLines"] != 5 || p[1].(map[string]any)["oldStart"] != 14 || p[1].(map[string]any)["oldLines"] != 7 {
		t.Fatalf("two hunks: %v", p)
	}
	res = map[string]any{"filePath": file}
	ccEditPatch(res, json.RawMessage(`{"edit":{"hunks":[{"old_start":2,"new_start":2,"old_lines":["2"],"new_lines":["X"]}]}}`))
	if _, ok := res["originalFile"]; ok {
		t.Fatal("a changed file was patched back")
	}
}

// OWN-122, Claude Code 2.1.358 (live, parity runs oddedit, oddedit2):
// a Write over a file is an "update" with the file before and the
// patch, a last line without a newline marked as diff marks it; an
// Edit of a file the session had not seen says so.
func TestWriteUpdateAndUnseenEditResult(t *testing.T) {
	file := filepath.Join(t.TempDir(), "w.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := map[string]any{"filePath": file}
	ccEditPatch(res, json.RawMessage(`{"file_change":{"old_newline":true},"edit":{"hunks":[{"old_start":1,"new_start":1,"old_lines":["secret"],"new_lines":["x"]}]}}`))
	got, _ := json.Marshal(res["structuredPatch"])
	if res["originalFile"] != "secret\n" || string(got) != `[{"lines":["-secret","+x","\\ No newline at end of file"],"newLines":1,"newStart":1,"oldLines":1,"oldStart":1}]` {
		t.Errorf("originalFile %q, structuredPatch %s", res["originalFile"], got)
	}
	res = map[string]any{"filePath": file}
	ccEditPatch(res, json.RawMessage(`{"file_change":{"old_newline":false},"edit":{"hunks":[{"old_start":1,"new_start":1,"old_lines":["no newline"],"new_lines":["x"]}]}}`))
	got, _ = json.Marshal(res["structuredPatch"])
	if res["originalFile"] != "no newline" || !strings.Contains(string(got), `["-no newline","\\ No newline at end of file","+x","\\ No newline at end of file"]`) {
		t.Errorf("originalFile %q, structuredPatch %s", res["originalFile"], got)
	}
	res = map[string]any{"filePath": file}
	ccEditPatch(res, json.RawMessage(`{"file_change":{"unseen":true}}`))
	if _, near := res["nearbyLines"]; res["contentNotInModelContext"] != true || near {
		t.Errorf("unseen, no lines listed: %v", res)
	}
	res = map[string]any{"filePath": file}
	ccEditPatch(res, json.RawMessage(`{"file_change":{"unseen":true,"nearby":""}}`))
	if res["contentNotInModelContext"] != true || res["nearbyLines"] != "" {
		t.Errorf("unseen, an empty list: %v", res)
	}
	res = map[string]any{"filePath": file}
	ccEditPatch(res, json.RawMessage(`{}`))
	if len(res) != 1 {
		t.Errorf("a seen file: %v", res)
	}
}

// OWN-122: originalFile and structuredPatch from the text the result
// carries, as Claude Code 2.1.358 writes them (live, parity runs oddedit
// steps 11, 29, 41 and oddedit2 steps 60, 69, 72).
func TestPatchFromTheOriginalText(t *testing.T) {
	hunk := func(start int, old, nw []string) map[string]any {
		return map[string]any{"old_start": start, "new_start": start, "old_lines": old, "new_lines": nw}
	}
	for _, c := range []struct {
		name     string
		res      map[string]any
		original string
		newline  bool
		hunks    []map[string]any
		patch    string
		content  string
	}{
		{"mark", map[string]any{}, "\ufeffbom line\nnext\n", true, []map[string]any{hunk(1, []string{"bom line"}, []string{"BOM LINE"})},
			`[{"lines":["-\ufeffbom line","+\ufeffBOM LINE"," next"],"newLines":2,"newStart":1,"oldLines":2,"oldStart":1}]`, ""},
		{"empty old_string", map[string]any{"newString": "created by edit\n"}, "", true, nil,
			`[{"lines":["+created by edit"],"newLines":1,"newStart":1,"oldLines":0,"oldStart":1}]`, ""},
		{"no newline before", map[string]any{}, "replaced without read", true, []map[string]any{hunk(1, []string{"replaced without read"}, []string{"kept", "", ""})},
			`[{"lines":["-replaced without read","\\ No newline at end of file","+kept","+","+"],"newLines":3,"newStart":1,"oldLines":1,"oldStart":1}]`, ""},
		{"a Write over a marked file", map[string]any{"type": "update", "content": "replaced\n"}, "\ufeffbom line\nnext\n", false, nil,
			`[{"lines":["-\ufeffbom line","-next","+\ufeffreplaced"],"newLines":1,"newStart":1,"oldLines":2,"oldStart":1}]`, "\ufeffreplaced\n"},
		{"the last line taken off", map[string]any{}, "al\npha line\nsecond line\nthird line\n", true, []map[string]any{hunk(4, []string{"third line"}, nil)},
			`[{"lines":[" al"," pha line"," second line","-third line"],"newLines":3,"newStart":1,"oldLines":4,"oldStart":1}]`, ""},
		{"every line taken off", map[string]any{}, "inner one\ninner two\n", false, []map[string]any{hunk(1, []string{"inner one", "inner two"}, nil)},
			`[{"lines":["-inner one","-inner two"],"newLines":0,"newStart":1,"oldLines":2,"oldStart":1}]`, ""},
	} {
		content, _ := json.Marshal(map[string]any{
			"edit":        map[string]any{"path": "/nowhere/x.txt", "hunks": c.hunks},
			"file_change": map[string]any{"original": c.original, "new_newline": c.newline},
		})
		ccEditPatch(c.res, content)
		patch, _ := json.Marshal(c.res["structuredPatch"])
		// The mark is written out in the raw strings above.
		c.patch = strings.ReplaceAll(c.patch, `\ufeff`, "\ufeff")
		if c.res["originalFile"] != c.original || string(patch) != c.patch {
			t.Errorf("%s: originalFile %q, patch %s, want %s", c.name, c.res["originalFile"], patch, c.patch)
		}
		if c.content != "" && c.res["content"] != c.content {
			t.Errorf("%s: content %q", c.name, c.res["content"])
		}
	}
}

// OWN-122: the tool_use_result of a failed call (Claude Code 2.1.358).
func TestErrorResultPrefix(t *testing.T) {
	for in, want := range map[string]string{
		"File does not exist.": "Error: File does not exist.",
		"Error calling tool (Edit): EISDIR: illegal operation on a directory, read": "Error calling tool (Edit): EISDIR: illegal operation on a directory, read",
		"InputValidationError: [\n  {}\n]":                                          "InputValidationError: [\n  {}\n]",
	} {
		if got := ccErrorResult(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// OWN-122: an Edit input the schema refuses is echoed without the
// default of replace_all (Claude Code 2.1.358).
func TestEditInputComplete(t *testing.T) {
	for in, want := range map[string]bool{
		`{"file_path":"/a","old_string":"a","new_string":"b"}`: true,
		`{"file_path":"/a","old_string":"a"}`:                  false,
		`{"file_path":"/a","old_string":1,"new_string":"b"}`:   false,
	} {
		if got := editInputComplete(json.RawMessage(in)); got != want {
			t.Errorf("%s: %v", in, got)
		}
	}
}

// OWN-122: a Bash tool_use_result as Claude Code 2.1.358 writes it for a
// command that wrote nothing, a cd out of the workspace and a command
// its timeout moved to the background (live, parity run oddbash).
func TestBashResultParts(t *testing.T) {
	get := func(input, out string) map[string]any {
		return ccToolUseResult("Bash", json.RawMessage(input), out).(map[string]any)
	}
	if r := get(`{"command":""}`, "(Bash completed with no output)"); r["stdout"] != "" {
		t.Errorf("no output: %v", r)
	}
	if r := get(`{"command":"cd /tmp && pwd"}`, "/tmp\nShell cwd was reset to /ws"); r["stdout"] != "/tmp" || r["stderr"] != "\nShell cwd was reset to /ws" {
		t.Errorf("cwd reset: %v", r)
	}
	r := get(`{"command":"sleep 3","timeout":500}`, "Command did not complete within its 1s timeout and was moved to the background (ID: prc_1). Output is being written to: /h/procs/prc_1.log. You will be notified when it completes.")
	if r["stdout"] != "" || r["backgroundTaskId"] != "prc_1" || r["backgroundOutputPath"] != "/h/procs/prc_1.log" || r["timedOutAfterMs"] != int64(500) {
		t.Errorf("moved to the background: %v", r)
	}
}
