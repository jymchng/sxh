package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// own106Run prints one turn made of the given items that ends with
// status and metadata.
func own106Run(t *testing.T, format, status, errText, errMessage string, meta map[string]string, items ...state.Item) (code int, out string) {
	t.Helper()
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	var o, e bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &o, errw: &e, format: format, cc: newCCOut("ses-1")}
	turn := func(typ, st string) state.Event {
		p := map[string]any{"turn_id": "turn-1", "status": st}
		for k, v := range meta {
			p[k] = v
		}
		if st != state.TurnRunning {
			p["error"], p["error_message"] = errText, errMessage
		}
		ev := f.Event(typ, p)
		ev.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: st, Metadata: map[string]string{}}
		if st != state.TurnRunning {
			ev.Turn.Error, ev.Turn.ErrorMessage = errText, errMessage
			for k, v := range meta {
				ev.Turn.Metadata[k] = v
			}
		}
		return ev
	}
	done := make(chan int, 1)
	go func() { done <- r.run(context.Background(), "say hi", make(chan os.Signal)) }()
	for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
		time.Sleep(time.Millisecond)
	}
	evs := []state.Event{turn("turn.started", state.TurnRunning)}
	for i := range items {
		it := items[i]
		it.SessionID, it.TurnID = "ses-1", "turn-1"
		ev := f.Event("message.created", map[string]any{"item_id": it.ID, "turn_id": "turn-1", "type": it.Type})
		it.Seq = ev.Sequence
		ev.Item = &it
		evs = append(evs, ev)
	}
	typ := "turn.failed"
	if status == state.TurnCancelled {
		typ = "turn.cancelled"
	}
	f.Emit(append(evs, turn(typ, status))...)
	return ended(t, done), o.String()
}

func own106Item(id, typ string, content map[string]any) state.Item {
	b, _ := json.Marshal(content)
	return state.Item{ID: id, Type: typ, Content: b}
}

// A prompt a hook stopped or blocked ends a print run with success, the
// hook's text and no turn (Claude Code 2.1.354, captures
// cc-2.1.354/print/prompt-hook.txt).
func TestHeadlessPromptHook(t *testing.T) {
	const text = "UserPromptSubmit operation blocked by hook:\ncmd block\n\nOriginal prompt: say hi"
	item := own106Item("i1", state.ItemSystem, map[string]any{"text": text, "kind": "prompt_hook", "level": "glyph_notice",
		"prompt_hook": map[string]any{"kind": "blocked", "event": "UserPromptSubmit", "reason": "cmd block", "reason_at": 44, "reason_end": 53, "prompt_at": 72}})
	for _, format := range []string{"", formatJSON, formatStreamJSON} {
		code, out := own106Run(t, format, state.TurnCancelled, "blocked: "+text, "", map[string]string{"prompt_hook": "blocked"}, item)
		if code != exitOK {
			t.Errorf("%q: exit %d", format, code)
		}
		if format == "" {
			if out != text+"\n" {
				t.Errorf("text %q", out)
			}
			continue
		}
		lines := ndjson(t, out)
		res := lines[len(lines)-1]
		ending, _ := res["prompt_ending"].(map[string]any)
		_, terminal := res["terminal_reason"]
		_, status := res["api_error_status"]
		if res["subtype"] != "success" || res["is_error"] != false || res["result"] != text || res["num_turns"] != 0.0 || res["stop_reason"] != nil ||
			ending["kind"] != "blocked_by_hook" || terminal || status || res["errors"] != nil {
			t.Errorf("%q: %v", format, res)
		}
		if format == formatStreamJSON {
			var note map[string]any
			for _, l := range lines {
				if l["subtype"] == "informational" {
					note = l
				}
				if strings.Contains(toJSON(l), "Request interrupted") {
					t.Errorf("an interruption: %v", l)
				}
			}
			if toJSON(note["prompt_submit_outcome"]) != `{"kind":"blocked_by_hook","prompt_kept":false,"reason":"cmd block"}` ||
				toJSON(note["prompt_hook_notice"]) != `{"content_length":78,"event":"UserPromptSubmit","kind":"blocked","prompt_at":72,"reason_at":44,"reason_end":53}` {
				t.Errorf("notice %v", note)
			}
		}
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// D354-24: a refused response ends a print run as an API error, exit 1,
// in every format, without structured_output.
func TestHeadlessRefusal(t *testing.T) {
	const text = "API Error: Opus 5.5's safeguards flagged this message (https://www.anthropic.com/legal/aup). This sometimes happens with safe, normal conversations.\n\nLearn more: https://support.claude.com/en/articles/8106465"
	meta := map[string]string{"error_refusal": `{"model":"claude-opus-5-5","message_id":"msg_1"}`, "error_api": "other", "error_code": "provider_bad_request"}
	partial := own106Item("i1", state.ItemAssistant, map[string]any{"text": "partial"})
	for _, format := range []string{"", formatJSON, formatStreamJSON} {
		code, out := own106Run(t, format, state.TurnFailed, "agent: refused", text, meta, partial)
		if code != exitError {
			t.Errorf("%q: exit %d", format, code)
		}
		if format == "" {
			if strings.Contains(out, "partial") || !strings.Contains(out, "safeguards flagged") {
				t.Errorf("text %q", out)
			}
			continue
		}
		lines := ndjson(t, out)
		res := lines[len(lines)-1]
		if res["subtype"] != "success" || res["is_error"] != true || res["stop_reason"] != "refusal" || res["terminal_reason"] != "api_error" ||
			res["structured_output"] != nil || res["errors"] != nil || res["result"] != text {
			t.Errorf("%q: %v", format, res)
		}
		if format == formatStreamJSON {
			if got := kinds(lines); !strings.Contains(got, "system/model_refusal_no_fallback assistant result/success") {
				t.Errorf("messages %s", got)
			}
		}
	}
}

// The task messages of a workflow and a subagent in stream-json (Claude
// Code 2.1.354, captures cc-2.1.354/print/workflow-progress.txt and
// subagent-stream.txt).
func TestHeadlessTaskMessages354(t *testing.T) {
	var out bytes.Buffer
	f := daemonlink.NewFake()
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
	send := func(typ string, p map[string]any) {
		e := f.Event(typ, p)
		s.Apply(e)
		r.ccTask(s, e)
	}
	row := func(st string, calls int) map[string]any {
		return map[string]any{"task_id": "w1", "row": map[string]any{"type": "workflow_agent", "index": 1, "label": "a", "phaseIndex": 1, "phaseTitle": "one", "agentId": "x", "state": st, "toolCalls": calls}}
	}
	script := t.TempDir() + "/w.js"
	if err := os.WriteFile(script, []byte("return 1"), 0o600); err != nil {
		t.Fatal(err)
	}
	send("workflow.started", map[string]any{"task_id": "w1", "call_id": "c1", "name": "w", "description": "probe", "status": "running", "script_path": script, "output_file": "/o"})
	send("workflow.progress", map[string]any{"task_id": "w1", "row": map[string]any{"type": "workflow_phase", "index": 1, "title": "one"}})
	// An agent that waits, and the tokens of its last answer, write no
	// line of their own.
	send("workflow.progress", map[string]any{"task_id": "w1", "row": map[string]any{"type": "workflow_agent", "index": 1, "label": "a", "state": "start"}})
	send("workflow.progress", row("start", 0))
	send("workflow.progress", row("start", 0))
	send("workflow.progress", row("start", 1))
	last := row("progress", 1)
	last["row"].(map[string]any)["tokens"] = 101
	send("workflow.progress", last)
	send("workflow.progress", row("done", 1))
	send("workflow.ended", map[string]any{"task_id": "w1", "status": "completed"})
	send("subagent.started", map[string]any{"child_session_id": "k1", "call_id": "c2", "subagent_type": "general-purpose", "description": "child", "prompt": "do it"})
	send("subagent.completed", map[string]any{"child_session_id": "k1", "call_id": "c2", "status": "failed", "error": "agent: raw",
		"failure": map[string]any{"text": "Agent terminated early due to an API error: API Error: 400 bad (error type unknown)", "message": "API Error: 400 bad", "details": "error type unknown"}})
	lines := ndjson(t, out.String())
	// No line for the phase alone: Claude Code 2.1.358 gathers it with
	// the agent that begins (parity run oddend/wfphase).
	want := "system/background_tasks_changed system/task_started system/task_progress system/task_progress system/task_progress " +
		"system/task_updated system/task_notification system/background_tasks_changed system/task_started user system/task_updated system/task_notification"
	if got := kinds(lines); got != want {
		t.Fatalf("messages\n%s\nwant\n%s", got, want)
	}
	if lines[1]["prompt"] != "return 1" || lines[2]["description"] != "one: a" || lines[2]["last_tool_name"] != "a" ||
		toJSON(lines[3]["workflow_agent_tool_calls"]) != `[{"index":1,"toolCalls":1}]` || lines[3]["workflow_progress"] != nil || lines[6]["output_file"] != "/o" {
		t.Errorf("workflow: %s", out.String())
	}
	if m := lines[9]; m["parent_tool_use_id"] != "c2" || !strings.Contains(toJSON(m), "do it") {
		t.Errorf("prompt: %v", m)
	}
	if m := lines[11]; m["summary"] != "Agent terminated early due to an API error: API Error: 400 bad (error type unknown)" ||
		toJSON(m["failure"]) != `{"details":"error type unknown","message":"API Error: 400 bad"}` {
		t.Errorf("failure: %v", m)
	}
}

// The API error message of a failed turn (captures
// cc-2.1.354/print/api-errors.txt): the daemon's class, the words of the
// server apart from Claude Code's own, and api_error.
func TestHeadlessAPIErrorMessage(t *testing.T) {
	r := headlessRun{sid: "ses-1"}
	for _, c := range []struct {
		text   string
		status string
		meta   map[string]string
		want   string
	}{
		{"API Error: 400 bad thing", "400", nil, `"unknown" null {"server_message":"bad thing"}`},
		{"Failed to authenticate. API Error: 401 no key", "401", map[string]string{"error_class": "authentication_failed"},
			`"authentication_failed" null {"own_words":"Failed to authenticate.","server_message":"no key"}`},
		{"API Error: 403 no", "403", map[string]string{"error_class": "authentication_failed", "error_api": "request_forbidden"},
			`"authentication_failed" "request_forbidden" {"server_message":"no"}`},
		{"API Error: Request rejected (429) · slow", "429", nil, `"rate_limit" null {"server_message":"slow"}`},
		{"API Error: 529 busy. This is a server-side issue, usually temporary — try again in a moment. If it persists, check your inference gateway (127.0.0.1:1).", "529", nil,
			`"server_error" null {"server_message":"busy"}`},
		{"There's an issue with the selected model (m).", "404", map[string]string{"error_class": "model_not_found"}, `"model_not_found" null null`},
	} {
		m := r.apiErrorMessage(&state.Turn{ID: "t1", Metadata: c.meta}, c.text, json.RawMessage(c.status), "")
		var got []string
		for _, k := range []string{"error", "api_error", "api_error_params"} {
			b, _ := json.Marshal(m[k])
			got = append(got, string(b))
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%s: %s, want %s", c.text, g, c.want)
		}
	}
}

// D354-35: the background wait ceiling does not end the run while a
// wakeup is pending.
func TestHeadlessCeilingWaitsForWakeup(t *testing.T) {
	t.Setenv("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS", "150")
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	var out, errw bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, waitBackground: true}
	done := make(chan int, 1)
	go func() { done <- r.run(context.Background(), "start it", make(chan os.Signal)) }()
	for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
		time.Sleep(time.Millisecond)
	}
	started := f.Event("turn.started", map[string]any{"turn_id": "turn-1"})
	started.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnRunning}
	completed := f.Event("turn.completed", map[string]any{"turn_id": "turn-1"})
	completed.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnCompleted}
	f.Emit(started, f.Event("subagent.started", map[string]any{"child_session_id": "ses-c", "call_id": "c1", "turn_id": "turn-1", "description": "Look", "background": true}),
		f.Event("schedule.created", map[string]any{"schedule_id": "sch_1", "schedule": map[string]any{"id": "sch_1", "prompt": "check", "kind": "once",
			"created_by": "agent", "enabled": true, "next_run_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}}), completed)
	select {
	case code := <-done:
		t.Fatalf("the run ended (%d) with a wakeup pending: %q", code, errw.String())
	case <-time.After(900 * time.Millisecond):
	}
	f.Emit(f.Event("schedule.ended", map[string]any{"schedule_id": "sch_1", "reason": "cancelled"}))
	select {
	case code := <-done:
		if code != exitOK || !strings.Contains(errw.String(), "keeps running in sxh-daemon") {
			t.Errorf("code %d stderr %q", code, errw.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait did not end after the wakeup was gone")
	}
}
