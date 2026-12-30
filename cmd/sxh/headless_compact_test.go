package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

// The continuation message of a print-mode /compact is the text the
// daemon gives the model (history.SummaryText).
func TestCompactionContentText(t *testing.T) {
	for _, c := range []history.Compaction{
		{Summary: "<analysis>Short.</analysis>\n<summary>Parity summary of the conversation.</summary>", TranscriptPath: "/x/s.jsonl"},
		{Summary: "<summary>\nA\n</summary>", ToolsUsed: []string{"Bash", "Read"}, Kept: true},
		// In the middle of a turn: the sentence to resume (OWN-122).
		{Summary: "<summary>\nA\n</summary>", Kept: true, Automatic: true, TranscriptPath: "/x/s.jsonl"},
		// The starting prompt left out of the summary request.
		{Summary: "<summary>\nA\n</summary>", Kept: true, Truncated: true, TranscriptPath: "/x/s.jsonl"},
		{Summary: "<summary>\nA\n</summary>", Kept: true, Truncated: true, Automatic: true},
	} {
		got := compactionContent{Summary: c.Summary, ToolsUsed: c.ToolsUsed, Kept: c.Kept, TranscriptPath: c.TranscriptPath, Automatic: c.Automatic, Truncated: c.Truncated}.text()
		// The daemon's text for the model ends with the newline a
		// request puts after a text block another block follows; the
		// message Claude Code 2.1.351 writes does not (captured, the
		// compact/plain parity run).
		if want := history.SummaryText(c); !c.Kept && got+"\n" != want || c.Kept && got != want {
			t.Errorf("text:\n%q\nwant\n%q", got, want)
		}
	}
}

// OWN-122, COMPACT-29: an automatic compaction in the middle of a print
// run writes Claude Code 2.1.358's lines (live, parity run autocompact):
// the status when it starts, then either the failure with its reason,
// or the success, the boundary and the message the model reads, whose
// text has the sentence to resume. A summary request's usage is kept
// out of the conversation's (the result's usage, the last response).
func TestStreamJSONAutomaticCompaction(t *testing.T) {
	link := daemonlink.NewFake()
	s := state.New()
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
	r.cc.newTurn(func() any { return map[string]any{"type": "system", "subtype": "init", "session_id": "ses-1"} })
	comp := history.Compaction{Summary: "<summary>S</summary>", Automatic: true, Kept: true, TranscriptPath: "/x/s.jsonl", ToolsUsed: []string{"Bash"}}
	raw, _ := json.Marshal(comp)
	// The events in the order the daemon numbers them.
	withItem := func(e state.Event, it state.Item) state.Event {
		e.Item = &it
		return e
	}
	for _, e := range []state.Event{
		link.Event("turn.started", map[string]any{"turn_id": "turn-1"}),
		withItem(link.Event("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemAssistant}),
			state.Item{ID: "it-2", Seq: 2, SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemAssistant, Content: []byte(`{"text":"hi"}`)}),
		link.Event("usage.recorded", map[string]any{"turn_id": "turn-1", "input_tokens": 140000, "output_tokens": 10, "stop_reason": "tool_use"}),
		link.Event("session.compacting", map[string]any{"turn_id": "turn-1", "automatic": true, "phase": "started"}),
		link.Event("usage.recorded", map[string]any{"turn_id": "turn-1", "input_tokens": 500, "output_tokens": 7, "purpose": "compaction"}),
		link.Event("session.compacting", map[string]any{"turn_id": "turn-1", "automatic": true, "phase": "failed", "error_code": "summarization produced empty response"}),
		link.Event("session.compacting", map[string]any{"turn_id": "turn-1", "automatic": true, "phase": "started"}),
		withItem(link.Event("message.created", map[string]any{"item_id": "it-9", "turn_id": "turn-1", "type": "compaction"}),
			state.Item{ID: "it-9", Seq: 9, SessionID: "ses-1", TurnID: "turn-1", Type: "compaction", Content: raw}),
		link.Event("usage.recorded", map[string]any{"turn_id": "turn-1", "input_tokens": 600, "output_tokens": 8, "purpose": "compaction"}),
		link.Event("session.compacted", map[string]any{"turn_id": "turn-1", "item_id": "it-9", "automatic": true, "tokens_before": 150000, "tokens_after": 2000,
			"pre_tokens": 159480, "post_tokens": 22254, "through_seq": 1}),
		link.Event("session.context_window_raised", map[string]any{"turn_id": "turn-1", "from_window": 400000, "to_window": 631900}),
	} {
		s.Apply(e)
		r.ccEvent(s, e, "turn-1")
	}
	lines := ndjson(t, out.String())
	var got []string
	for _, m := range lines {
		k := kinds([]map[string]any{m})
		if m["subtype"] == "status" {
			k += fmt.Sprintf(":%v:%v", m["status"], m["compact_result"])
		}
		got = append(got, k)
	}
	want := "system/init assistant system/status:compacting:<nil> system/status:<nil>:failed system/status:compacting:<nil> system/status:<nil>:success system/compact_boundary user system/informational"
	if strings.Join(got, " ") != want {
		t.Fatalf("lines:\n%s\nwant\n%s", strings.Join(got, " "), want)
	}
	if lines[3]["compact_error"] != "summarization produced empty response" || lines[2]["compact_output_chars"] != float64(0) {
		t.Errorf("status lines: %v, %v", lines[2], lines[3])
	}
	meta, _ := lines[6]["compact_metadata"].(map[string]any)
	// Claude Code's coarse counts when the daemon gives them, and the
	// messages kept behind the summary (COMPACT-30).
	if meta["trigger"] != "auto" || meta["pre_tokens"] != float64(159480) || meta["post_tokens"] != float64(22254) || meta["cumulative_dropped_tokens"] != float64(137226) {
		t.Errorf("boundary: %v", meta)
	}
	kept := ccUUID("it-2")
	seg, _ := meta["preserved_segment"].(map[string]any)
	msgs, _ := meta["preserved_messages"].(map[string]any)
	if seg["head_uuid"] != kept || seg["tail_uuid"] != kept || seg["anchor_uuid"] != lines[7]["uuid"] || msgs["anchor_uuid"] != lines[7]["uuid"] ||
		fmt.Sprint(msgs["uuids"]) != "["+kept+"]" || fmt.Sprint(msgs["all_uuids"]) != "["+kept+"]" || lines[1]["uuid"] != kept {
		t.Errorf("preserved: %v, %v (the kept line %v, the summary line %v)", seg, msgs, lines[1]["uuid"], lines[7]["uuid"])
	}
	if got := keptLineUUIDs(s.Items(), s.Item("it-9"), 5); got != nil {
		t.Errorf("nothing was kept after sequence 5: %v", got)
	}
	msg, _ := lines[7]["message"].(map[string]any)
	blocks, _ := msg["content"].([]any)
	if len(blocks) != 1 || lines[7]["isSynthetic"] != true {
		t.Fatalf("summary line: %v", lines[7])
	}
	if text, _ := blocks[0].(map[string]any)["text"].(string); text != history.SummaryText(comp) ||
		!strings.Contains(text, "/x/s.jsonl\nContinue the conversation from where it left off") || !strings.HasSuffix(text, "may already have happened in them.") {
		t.Errorf("summary text:\n%q\nwant\n%q", text, history.SummaryText(comp))
	}
	if lines[8]["content"] != "Raised this conversation's auto-compact window from 400k to 631.9k tokens \u00b7 /context to see why" || lines[8]["tag"] != "auto_compact_window" || lines[8]["level"] != "notice" {
		t.Errorf("raise line: %v", lines[8])
	}
	// The summary requests: not the conversation's usage, not a response.
	if u := r.cc.compactUsage; u.Input != 1100 || u.Output != 15 || u.Requests != 2 || r.cc.compactions != 1 {
		t.Errorf("compaction usage %+v, compactions %d", u, r.cc.compactions)
	}
	if r.cc.lastUsage["input_tokens"] != int64(140000) || r.cc.stopReason != "tool_use" {
		t.Errorf("the last response's usage %v, stop reason %q", r.cc.lastUsage, r.cc.stopReason)
	}
	if got := usageLess(headlessUsage{InputTokens: 141100, OutputTokens: 25}, r.cc.compactUsage); got.InputTokens != 140000 || got.OutputTokens != 10 {
		t.Errorf("usage without the summary requests: %+v", got)
	}
}

func TestCCRetryError(t *testing.T) {
	for kind, want := range map[string]string{"server": "server_error", "rate_limit": "rate_limit", "overloaded": "overloaded", "network": "unknown"} {
		if got := ccRetryError(kind); got != want {
			t.Errorf("%s: %s, want %s", kind, got, want)
		}
	}
}

// HEAD-04: --include-partial-messages writes Claude Code 2.1.339's
// order: status requesting, message_start, the block's start and
// deltas, its assistant message, then content_block_stop,
// message_delta and message_stop.
func TestStreamJSONPartialOrder(t *testing.T) {
	link := daemonlink.NewFake()
	s := state.New()
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1"), partial: true}
	r.cc.newTurn(func() any { return map[string]any{"type": "system", "subtype": "init", "session_id": "ses-1"} })
	created := link.Event("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemAssistant})
	created.Item = &state.Item{ID: "it-2", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemAssistant,
		Content: []byte(`{"text":"hi","message_id":"msg_9","start_usage":{"input_tokens":100,"output_tokens":1,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}`)}
	for _, e := range []state.Event{
		link.Event("turn.started", map[string]any{"turn_id": "turn-1"}),
		link.Event("message.started", map[string]any{"turn_id": "turn-1", "item_id": "it-2", "message_id": "msg_9",
			"usage": map[string]any{"input_tokens": 100, "output_tokens": 1}}),
		link.Event("message.delta", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "delta": "hi"}),
		link.Event("usage.recorded", map[string]any{"turn_id": "turn-1", "output_tokens": 3, "stop_reason": "end_turn"}),
		created,
	} {
		s.Apply(e)
		r.ccEvent(s, e, "turn-1")
	}
	var got []string
	for _, m := range ndjson(t, out.String()) {
		k := kinds([]map[string]any{m})
		if ev, ok := m["event"].(map[string]any); ok {
			k += ":" + ev["type"].(string)
		}
		got = append(got, k)
	}
	want := "system/init system/status stream_event:message_start stream_event:content_block_start stream_event:content_block_delta assistant stream_event:content_block_stop stream_event:message_delta stream_event:message_stop"
	if strings.Join(got, " ") != want {
		t.Fatalf("order:\n%s\nwant\n%s", strings.Join(got, " "), want)
	}
	// Claude Code 2.1.351 (parity plain/partial and the stream-json
	// runs): message_start carries the API message id and its usage,
	// every stream event the id as api_message_id, and the assistant
	// message the usage as streamed (output_tokens 1), not the final one.
	for _, m := range ndjson(t, out.String()) {
		if ev, ok := m["event"].(map[string]any); ok {
			if m["api_message_id"] != "msg_9" {
				t.Fatalf("api_message_id: %v", m)
			}
			if ev["type"] == "message_start" {
				msg := ev["message"].(map[string]any)
				u := msg["usage"].(map[string]any)
				if msg["id"] != "msg_9" || u["input_tokens"] != float64(100) || u["output_tokens"] != float64(1) {
					t.Fatalf("message_start: %v", msg)
				}
			}
		}
		if m["type"] == "assistant" {
			u := m["message"].(map[string]any)["usage"].(map[string]any)
			if u["output_tokens"] != float64(1) || u["input_tokens"] != float64(100) {
				t.Fatalf("assistant usage: %v", u)
			}
		}
	}
	if len(r.cc.begun) != 1 || r.cc.begun[0] != "msg_9" {
		t.Fatalf("begun: %v", r.cc.begun)
	}
}

func TestCCAPIErrorCategory(t *testing.T) {
	for _, c := range []struct {
		kind   string
		status int
		text   string
		want   string
	}{
		{"", 401, "Invalid API key · Fix external API key", "authentication_failed"},
		{"", 400, "Credit balance is too low", "billing_error"},
		{"overloaded", 529, "API Error: Repeated 529 Overloaded errors", "server_error"},
		{"", 400, "API Error: 400 bad thing", "unknown"},
		{"", 500, "API Error: 500", "server_error"},
	} {
		if got := ccAPIErrorCategory(c.kind, c.status, c.text); got != c.want {
			t.Errorf("%v: %s, want %s", c, got, c.want)
		}
	}
}

// HEAD-04: served_by_anthropic follows the session's provider.
func TestServedByAnthropic(t *testing.T) {
	ml := func(typ, base string) client.ModelList {
		return client.ModelList{Session: &client.SessionModel{Provider: "p"}, Providers: []client.ModelProvider{{Name: "p", Type: typ, BaseURL: base}}}
	}
	for _, c := range []struct {
		l    client.ModelList
		want bool
	}{
		{ml("anthropic", ""), true},
		{ml("anthropic", "https://api.anthropic.com"), true},
		{ml("anthropic", "http://127.0.0.1:4000"), false},
		{ml("openai", "https://api.anthropic.com"), false},
	} {
		if got := servedByAnthropic(c.l); got != c.want {
			t.Errorf("%+v: %v", c.l.Providers[0], got)
		}
	}
}

// Claude Code 2.1.351 (probed with a subagent slower than its main
// turn): the result of a turn that ends while a background agent runs is
// held, and written before the next result or at the end of the run.
func TestStreamJSONHeldResult(t *testing.T) {
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1"), waitBackground: true}
	r.cc.initDone = true
	r.cc.holdResult = true
	mu := func(in int64) map[string]ccModelUsage { return map[string]ccModelUsage{"m": {InputTokens: in}} }
	since1, since2 := mu(300), mu(100)
	r.finishCC(ccResult{Type: "result", Subtype: "success", Result: ptr("first"), ModelUsage: mu(300), ModelUsageSinceLast: &since1, SubagentStats: &ccSubagentStats{Spawned: 1}})
	if out.Len() != 0 || r.cc.holdResult {
		t.Fatalf("held result written: %q", out.String())
	}
	r.emit(map[string]any{"type": "assistant", "session_id": "ses-1"})
	r.finishCC(ccResult{Type: "result", Subtype: "success", Result: ptr("second"), ModelUsage: mu(400), ModelUsageSinceLast: &since2, SubagentStats: &ccSubagentStats{Spawned: 1, Completed: 1}})
	var got []string
	for _, m := range ndjson(t, out.String()) {
		// The held result's subagent_stats are those at writing: the
		// agent it waited for has completed (agent/slow-sub.stream-json).
		if st, _ := m["subagent_stats"].(map[string]any); m["type"] == "result" && st["completed"] != 1.0 {
			t.Errorf("%v subagent_stats %v", m["result"], m["subagent_stats"])
		}
		got = append(got, fmt.Sprint(m["type"], ":", m["result"]))
		// The held result is built when written: the run's usage so far;
		// the next result has nothing since (agent.stream-json).
		if m["type"] == "result" {
			b, _ := json.Marshal([]any{m["modelUsage"], m["model_usage_since_last_result"]})
			want := `[{"m":{"cacheCreationEphemeral1hInputTokens":0,"cacheCreationEphemeral5mInputTokens":0,"cacheCreationInputTokens":0,"cacheReadInputTokens":0,"costBasis":"","inputTokens":400,"outputTokens":0,"thinkingTokens":0,"webSearchRequests":0}},`
			if m["result"] == "first" {
				want += `{"m":{"cacheCreationEphemeral1hInputTokens":0,"cacheCreationEphemeral5mInputTokens":0,"cacheCreationInputTokens":0,"cacheReadInputTokens":0,"costBasis":"","inputTokens":400,"outputTokens":0,"thinkingTokens":0,"webSearchRequests":0}}]`
			} else {
				want += `{}]`
			}
			if string(b) != want {
				t.Errorf("%v usage %s", m["result"], b)
			}
		}
	}
	if want := "assistant:<nil> result:first result:second"; strings.Join(got, " ") != want {
		t.Fatalf("order %q, want %q", strings.Join(got, " "), want)
	}
	r.cc.holdResult = true
	r.finishCC(ccResult{Type: "result", Subtype: "success", Result: ptr("third")})
	r.flushDeferred()
	if !strings.Contains(out.String(), `"result":"third"`) {
		t.Fatalf("end of run: %q", out.String())
	}
}

// Claude Code 2.1.358 (live, parity runs oddrefuse/sub-pp and mate-pp):
// the calls refused to a background agent are in the permission_denials
// of the held result that waited for it, not in the next result's.
func TestHeldResultTakesTheAgentsDenials(t *testing.T) {
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1"), waitBackground: true}
	r.cc.initDone = true
	r.cc.holdResult = true
	own := ccDenial{ToolName: "Write", ToolUseID: "c0", ToolInput: json.RawMessage(`{}`)}
	r.finishCC(ccResult{Type: "result", Subtype: "success", Result: ptr("first"), Denials: []ccDenial{own}})
	// The next result was built with the main conversation's denial and
	// the agent's two.
	sub := []ccDenial{{ToolName: "Bash", ToolUseID: "c1", ToolInput: json.RawMessage(`{}`)}, {ToolName: "Edit", ToolUseID: "c2", ToolInput: json.RawMessage(`{}`)}}
	r.cc.subAdded = len(sub)
	r.finishCC(ccResult{Type: "result", Subtype: "success", Result: ptr("second"), Denials: append([]ccDenial{own}, sub...)})
	got := map[string]int{}
	for _, m := range ndjson(t, out.String()) {
		if m["type"] == "result" {
			d, ok := m["permission_denials"].([]any)
			if !ok {
				t.Fatalf("%v: permission_denials %v", m["result"], m["permission_denials"])
			}
			got[fmt.Sprint(m["result"])] = len(d)
		}
	}
	if got["first"] != 3 || got["second"] != 1 {
		t.Fatalf("permission_denials %v, want first 3, second 1", got)
	}
}

// A subagent's refused call: its permission_denied line says why nobody
// was asked, and a refused Edit is recorded with Claude Code's
// normalized input (2.1.358, live, parity run oddrefuse/sub-pp).
func TestChildDeniedLineAndInput(t *testing.T) {
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, verbose: true, cc: newCCOut("ses-1")}
	r.cc.initDone = true
	cs := state.New()
	cs.Apply(itemEvent(daemonlink.NewFake(), "it-1", state.ItemToolCall, map[string]any{"call_id": "e1", "name": "Edit",
		"arguments": map[string]any{"file_path": "/w/notes.txt", "old_string": "a", "new_string": "b"}}))
	msg := "Permission to use Edit has been denied. " + childDeniedAdvice
	r.ccChildDenied(cs, "child-1", "e1", ccPendingDenial{tool: "Edit"}, msg)
	if len(r.cc.subDenials) != 1 || !strings.Contains(string(r.cc.subDenials[0].ToolInput), `"replace_all":false`) {
		t.Fatalf("denial %+v", r.cc.subDenials)
	}
	lines := ndjson(t, out.String())
	if len(lines) != 1 || lines[0]["decision_reason_type"] != "asyncAgent" || lines[0]["decision_reason"] != "Permission prompts are not available in this context" ||
		lines[0]["agent_id"] != "child-1" || lines[0]["message"] != msg {
		t.Fatalf("line %v", lines)
	}
}

func ptr(s string) *string { return &s }

// Claude Code 2.1.351 (parity harness errors/auth.stream-json): the API
// error message carries the failed response's request id.
func TestAPIErrorMessageRequestID(t *testing.T) {
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
	r.cc.initDone = true
	r.ccAPIErrorMessage(&state.Turn{ID: "t1", Metadata: map[string]string{"error_request_id": "req_stub"}}, "Invalid API key", json.RawMessage(`401`), "authentication_error")
	m := ndjson(t, out.String())
	if len(m) != 1 || m[0]["request_id"] != "req_stub" || m[0]["api_error_status"] != 401.0 {
		t.Fatalf("message %s", out.String())
	}
}

// Claude Code 2.1.353 (capture cc-2.1.353/long-message): a single
// exchange too long for the model says so in api_error_params; another
// too long request has api_error prompt_too_long.
func TestAPIErrorMessagePromptTooLong(t *testing.T) {
	for _, c := range []struct {
		text, key string
	}{
		{"Prompt is too long · the request is ~250000 tokens (limit 200000) and this conversation's own content is most of it. A single-exchange conversation cannot be compacted; start with less content (smaller files or pasted text).", "api_error_params"},
		{"Prompt is too long", "api_error"},
		{"Prompt is too long · automatic compaction failed: summarization produced empty response", "api_error_params"},
	} {
		var out bytes.Buffer
		r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
		r.cc.initDone = true
		r.ccAPIErrorMessage(&state.Turn{ID: "t1", Metadata: map[string]string{"error_api": "prompt_too_long"}}, c.text, json.RawMessage(`400`), "invalid_request_error")
		m := ndjson(t, out.String())
		if len(m) != 1 || m[0][c.key] == nil {
			t.Fatalf("%q: message %s", c.text, out.String())
		}
		if c.key == "api_error" && m[0]["api_error"] != "prompt_too_long" || c.key == "api_error_params" && m[0]["api_error"] != nil {
			t.Fatalf("%q: message %s", c.text, out.String())
		}
	}
}

// A compaction made because the provider refused the request as too long
// writes the same lines as one made at the threshold, and so does its
// failure (Claude Code 2.1.358, live, probes rf1 to rf5 of 2026-12-30):
// sxh wrote nothing of one that succeeded, and of a failure only
// too_few_groups and exhausted.
func TestStreamJSONReactiveCompaction(t *testing.T) {
	raw, _ := json.Marshal(history.Compaction{Summary: "<summary>S</summary>", Automatic: true, NoResume: true, Kept: true, Trigger: history.TriggerReactive, Truncated: true})
	started := map[string]any{"turn_id": "turn-1", "automatic": true, "phase": "started", "reactive": true}
	failed := map[string]any{"turn_id": "turn-1", "automatic": true, "phase": "failed", "reactive": true, "error_code": "API Error: 400 no"}
	for name, c := range map[string]struct {
		typ     string
		payload map[string]any
		want    string
	}{
		"stored": {"session.compacted", map[string]any{"turn_id": "turn-1", "item_id": "it-9", "automatic": true, "trigger": "reactive", "pre_tokens": 134, "post_tokens": 2779, "through_seq": 1},
			"system/status system/status system/compact_boundary user"},
		"failed": {"session.compacting", failed, "system/status system/status"},
	} {
		link, s := daemonlink.NewFake(), state.New()
		var out bytes.Buffer
		r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1")}
		r.cc.newTurn(func() any { return map[string]any{"type": "system", "subtype": "init", "session_id": "ses-1"} })
		r.emit(map[string]any{"type": "system", "subtype": "informational"}) // init is out
		out.Reset()
		events := []state.Event{link.Event("turn.started", map[string]any{"turn_id": "turn-1"}), link.Event("session.compacting", started)}
		if name == "stored" {
			item := link.Event("message.created", map[string]any{"item_id": "it-9", "turn_id": "turn-1", "type": "compaction"})
			item.Item = &state.Item{ID: "it-9", Seq: 9, SessionID: "ses-1", TurnID: "turn-1", Type: "compaction", Content: raw}
			events = append(events, item)
		}
		for _, e := range append(events, link.Event(c.typ, c.payload)) {
			s.Apply(e)
			r.ccEvent(s, e, "turn-1")
		}
		lines := ndjson(t, out.String())
		if got := kinds(lines); got != c.want {
			t.Fatalf("%s: %s, want %s", name, got, c.want)
		}
		if last := lines[len(lines)-1]; name == "failed" && last["compact_error"] != "API Error: 400 no" {
			t.Errorf("failed: %v", last)
		}
	}
}
