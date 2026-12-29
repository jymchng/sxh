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

// TestEarlierResultsAndRunStructuredOutput: -p --output-format json
// prints one result for a run that went on with a later turn (a
// background job's report). Claude Code 2.1.353 (D353-02, D353-25;
// probes of 2026-12-20, capture cc-2.1.353/earlier-results) gives it
// earlier_results, the result texts of the results before it, and the
// run's structured_output when the last turn gave none; that last turn
// is a success with its own text. In stream-json every result is
// written as it is: the later one a success without structured_output.
// sxh printed no earlier_results, and ended the later turn of a
// --json-schema run as error_max_structured_output_retries.
func TestEarlierResultsAndRunStructuredOutput(t *testing.T) {
	old := bgWaitGrace
	bgWaitGrace = 50 * time.Millisecond
	defer func() { bgWaitGrace = old }()
	turnOf := func(f *daemonlink.FakeLink, id, typ, status string) state.Event {
		e := f.Event(typ, map[string]any{"turn_id": id, "status": status})
		e.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: status}
		return e
	}
	item := func(f *daemonlink.FakeLink, turn, id, typ, content string) state.Event {
		e := f.Event("message.created", map[string]any{"item_id": id, "turn_id": turn, "type": typ})
		e.Item = &state.Item{ID: id, SessionID: "ses-1", TurnID: turn, Type: typ, Content: []byte(content), Seq: e.Sequence}
		return e
	}
	for _, format := range []string{formatJSON, formatStreamJSON} {
		f := daemonlink.NewFake()
		f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
		var out, errw bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: format, cc: newCCOut("ses-1"), waitBackground: true}
		done := make(chan int, 1)
		go func() { done <- r.run(context.Background(), "start it", make(chan os.Signal)) }()
		for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
			time.Sleep(time.Millisecond)
		}
		f.Emit(turnOf(f, "turn-1", "turn.started", state.TurnRunning),
			f.Event("subagent.started", map[string]any{"child_session_id": "ses-c", "call_id": "c1", "turn_id": "turn-1", "description": "Look", "subagent_type": "general-purpose", "background": true}),
			item(f, "turn-1", "it-s1", state.ItemToolCall, `{"call_id":"s1","name":"StructuredOutput","arguments":{"answer":"started"}}`),
			item(f, "turn-1", "it-s2", state.ItemToolResult, `{"call_id":"s1","output":"Structured output provided successfully"}`),
			item(f, "turn-1", "it-1", state.ItemAssistant, `{"text":"Started."}`),
			turnOf(f, "turn-1", "turn.completed", state.TurnCompleted))
		time.Sleep(4 * bgWaitGrace)
		f.Emit(f.Event("subagent.completed", map[string]any{"child_session_id": "ses-c", "call_id": "c1", "status": "completed"}),
			turnOf(f, "turn-2", "turn.started", state.TurnRunning), item(f, "turn-2", "it-2", state.ItemAssistant, `{"text":"Done."}`),
			turnOf(f, "turn-2", "turn.completed", state.TurnCompleted))
		select {
		case code := <-done:
			if code != exitOK {
				t.Errorf("%s: exit %d", format, code)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the run did not end", format)
		}
		if format == formatJSON {
			var res struct {
				Subtype    string          `json:"subtype"`
				IsError    bool            `json:"is_error"`
				Result     string          `json:"result"`
				Index      int             `json:"result_index"`
				Earlier    []string        `json:"earlier_results"`
				Structured json.RawMessage `json:"structured_output"`
			}
			if err := json.Unmarshal(out.Bytes(), &res); err != nil {
				t.Fatalf("json: %v: %s", err, out.String())
			}
			if res.Subtype != "success" || res.IsError || res.Result != "Done." || res.Index != 1 {
				t.Errorf("json result = %+v", res)
			}
			if len(res.Earlier) != 1 || !strings.Contains(res.Earlier[0], "answer") {
				t.Errorf("earlier_results = %q, want the first result's text", res.Earlier)
			}
			if string(res.Structured) != `{"answer":"started"}` {
				t.Errorf("structured_output = %s, want the run's", res.Structured)
			}
			continue
		}
		var results []map[string]any
		for _, m := range ndjson(t, out.String()) {
			if m["type"] == "result" {
				results = append(results, m)
			}
		}
		if len(results) != 2 {
			t.Fatalf("stream-json: %d results: %s", len(results), out.String())
		}
		if results[0]["subtype"] != "success" || results[0]["structured_output"] == nil {
			t.Errorf("first result = %v", results[0])
		}
		if results[1]["subtype"] != "success" || results[1]["is_error"] != false || results[1]["result"] != "Done." {
			t.Errorf("later result = %v, want a success with its text", results[1])
		}
		if _, has := results[1]["structured_output"]; has {
			t.Errorf("later result has structured_output: %v", results[1]["structured_output"])
		}
		if _, has := results[1]["earlier_results"]; has {
			t.Errorf("stream-json result has earlier_results")
		}
	}
}

// TestPrintModeErrorText: print mode names the flag, not the slash
// command, in the selected-model error (Claude Code 2.1.353, probe of
// 2026-12-20: "… Run --model to pick a different model.").
func TestPrintModeErrorText(t *testing.T) {
	in := "There's an issue with the selected model (claude-opus-5). It may not exist or you may not have access to it. Run /model to pick a different model."
	want := "There's an issue with the selected model (claude-opus-5). It may not exist or you may not have access to it. Run --model to pick a different model."
	if got := printModeErrorText(in); got != want {
		t.Errorf("printModeErrorText = %q", got)
	}
	// 2.1.354, captures cc-2.1.354/print/api-errors.txt.
	for in, want := range map[string]string{
		"Fix external API key · API Error: 401 said by server": "Failed to authenticate. API Error: 401 said by server",
		"Request too large (max 32MB). Accumulated images and attachments in the conversation pushed the request over the limit. Run /compact, or double press esc to go back and remove attachments.": "Request too large (max 32MB). Accumulated images and attachments in the conversation pushed the request over the limit. Remove older images or compact the conversation.",
	} {
		if got := printModeErrorText(in); got != want {
			t.Errorf("printModeErrorText = %q", got)
		}
	}
	if got := printModeErrorText("Credit balance is too low"); got != "Credit balance is too low" {
		t.Errorf("another text changed: %q", got)
	}
}

// TestModelFallbackLine: the daemon's model.fallback becomes Claude
// Code 2.1.353's system/model_fallback line of stream-json (probes of
// 2026-12-20, capture cc-2.1.353/model-step-down).
func TestModelFallbackLine(t *testing.T) {
	f := daemonlink.NewFake()
	var out bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1"), verbose: true}
	r.cc.initDone = true
	e := f.Event("model.fallback", map[string]any{"turn_id": "turn-1",
		"from": map[string]any{"provider": "claude", "model": "claude-opus-5-5"}, "to": map[string]any{"provider": "claude", "model": "claude-opus-5"},
		"fallback_reason": "model_not_found", "notice": "Switched to claude-opus-5 because claude-opus-5-5 is not available",
		"notice_named": "Switched to Opus 5 because Opus 5.5 is not available"})
	r.ccEvent(state.New(), e, "turn-1")
	lines := ndjson(t, out.String())
	if len(lines) != 1 {
		t.Fatalf("lines: %s", out.String())
	}
	m := lines[0]
	if m["type"] != "system" || m["subtype"] != "model_fallback" || m["trigger"] != "model_not_found" ||
		m["original_model"] != "claude-opus-5-5" || m["fallback_model"] != "claude-opus-5" ||
		m["content"] != "Switched to Opus 5 because Opus 5.5 is not available" || m["session_id"] != "ses-1" || m["uuid"] == nil || m["written_at"] == nil {
		t.Errorf("model_fallback line = %v", m)
	}
	// Another turn's switch is not this run's.
	out.Reset()
	r.ccEvent(state.New(), e, "turn-2")
	if out.Len() != 0 {
		t.Errorf("another turn's fallback was written: %s", out.String())
	}
	for reason, want := range map[string]string{"last_resort": "last_resort", "permission_denied": "model_not_found", "overloaded": "overloaded", "server_error": "server_error"} {
		if got := ccFallbackTrigger(reason); got != want {
			t.Errorf("trigger of %s = %s, want %s", reason, got, want)
		}
	}
}

// With --include-partial-messages a result always has
// begun_message_ids, empty when the turn was stopped before a response
// began (Claude Code 2.1.353, parity run sdk353/rwunanswered:
// `"begun_message_ids":[]` on the error_during_execution result);
// without the flag the key is absent. sxh left the empty list out.
func TestBegunMessageIDsWithPartialMessages(t *testing.T) {
	for _, partial := range []bool{true, false} {
		r := headlessRun{partial: partial, cc: newCCOut("ses-1")}
		var res ccResult
		r.ccResultExtras(&res, state.New())
		b, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(b), `"begun_message_ids":[]`); got != partial {
			t.Errorf("partial %v: %s", partial, b)
		}
		if partial {
			r.cc.noteBegun("msg_1")
			r.ccResultExtras(&res, state.New())
			if b, _ := json.Marshal(res); !strings.Contains(string(b), `"begun_message_ids":["msg_1"]`) {
				t.Errorf("a begun response: %s", b)
			}
		}
	}
}

// OWN-122: in stream-json a Bash call that wrote nothing has the
// sentence the model is sent as its content, a Grep call its structured
// result with the parts of the text (Claude Code 2.1.358, live, parity
// runs oddbg7 and oddsearch).
func TestStreamBashNoOutputAndSearchResult(t *testing.T) {
	turnOf := func(f *daemonlink.FakeLink, id, typ, status string) state.Event {
		e := f.Event(typ, map[string]any{"turn_id": id, "status": status})
		e.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: status}
		return e
	}
	item := func(f *daemonlink.FakeLink, turn, id, typ, content string) state.Event {
		e := f.Event("message.created", map[string]any{"item_id": id, "turn_id": turn, "type": typ})
		e.Item = &state.Item{ID: id, SessionID: "ses-1", TurnID: turn, Type: typ, Content: []byte(content), Seq: e.Sequence}
		return e
	}
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	var out, errw bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: formatStreamJSON, cc: newCCOut("ses-1")}
	done := make(chan int, 1)
	go func() { done <- r.run(context.Background(), "go", make(chan os.Signal)) }()
	for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
		time.Sleep(time.Millisecond)
	}
	f.Emit(turnOf(f, "turn-1", "turn.started", state.TurnRunning),
		item(f, "turn-1", "it-1", state.ItemToolCall, `{"call_id":"b1","name":"Bash","arguments":{"command":"python3 -c 1 &"}}`),
		item(f, "turn-1", "it-2", state.ItemToolResult, `{"call_id":"b1","output":""}`),
		item(f, "turn-1", "it-3", state.ItemToolCall, `{"call_id":"g1","name":"Grep","arguments":{"pattern":"alpha"}}`),
		item(f, "turn-1", "it-4", state.ItemToolResult, `{"call_id":"g1","output":"Found 1 file\na.go","search":{"mode":"files_with_matches","num_files":1,"total_files":1,"count":1}}`),
		item(f, "turn-1", "it-4a", state.ItemToolCall, `{"call_id":"e1","name":"Edit","arguments":{"file_path":"/tmp","old_string":"a","new_string":"b"}}`),
		item(f, "turn-1", "it-4b", state.ItemToolResult, `{"call_id":"e1","output":"<tool_use_error>Error calling tool (Edit): EISDIR: illegal operation on a directory, read</tool_use_error>","is_error":true}`),
		item(f, "turn-1", "it-4c", state.ItemToolCall, `{"call_id":"m1","name":"MarkChapter","arguments":{"title":"One"}}`),
		item(f, "turn-1", "it-4d", state.ItemToolResult, `{"call_id":"m1","output":"Chapter marked. Continue your current work."}`),
		item(f, "turn-1", "it-5", state.ItemAssistant, `{"text":"Done."}`),
		turnOf(f, "turn-1", "turn.completed", state.TurnCompleted))
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the run did not end")
	}
	// MarkChapter: an empty result, allowed by the tool itself.
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.Contains(l, `"tool_use_id":"m1"`) && (!strings.Contains(l, `"tool_use_result":{}`) || strings.Contains(l, "reason_type")) {
			t.Errorf("MarkChapter: %s", l)
		}
	}
	// A plain error: no "Error: " before a failure of the call itself,
	// and no tool_result_meta that would hold the id alone.
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.Contains(l, `"tool_use_id":"e1"`) && (!strings.Contains(l, `"tool_use_result":"Error calling tool (Edit): EISDIR`) || strings.Contains(l, "tool_result_meta")) {
			t.Errorf("the failed Edit: %s", l)
		}
	}
	if !strings.Contains(out.String(), `"tool_use_id":"e1"`) {
		t.Errorf("no result of the failed Edit:\n%s", out.String())
	}
	for _, want := range []string{
		`"content":"(Bash completed with no output)"`,
		`"tool_use_result":{"interrupted":false,"isImage":false,"noOutputExpected":false,"stderr":"","stdout":""}`,
		`"tool_use_result":{"filenames":["a.go"],"mode":"files_with_matches","numFiles":1,"totalFiles":1}`,
		`"parts":[{"kind":"wording","length":12},{"kind":"wording","length":1},{"kind":"files","length":4}]`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %s in:\n%s", want, out.String())
		}
	}
}

// OWN-122: the user message is named by a turn's first message_start
// event (with an empty owed_rows), its first assistant line and its
// result, and by no other line (Claude Code 2.1.358, live: parity runs
// sdk353/*, probe uu of round 5).
func TestUserMessageUUIDOnFirstLinesOfATurn(t *testing.T) {
	var out, errw bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &errw, format: formatStreamJSON, cc: newCCOut("ses-1")}
	r.cc.initDone, r.cc.userUUID, r.cc.userUUIDs = true, "u-1", []string{"u-1"}
	ev := func(t string) map[string]any {
		return map[string]any{"type": "stream_event", "event": map[string]any{"type": t}}
	}
	asst := func() map[string]any {
		return map[string]any{"type": "assistant", "message": map[string]any{"content": []any{}}}
	}
	for _, m := range []map[string]any{
		ev("message_start"), ev("content_block_start"), asst(), ev("message_stop"), asst(),
		ev("message_start"), asst(), {"type": "result", "subtype": "success"},
		ev("message_start"), asst(), // the next turn
	} {
		r.emit(m)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []bool{true, false, true, false, false, false, false, true, true, true}
	if len(lines) != len(want) {
		t.Fatalf("%d lines: %s", len(lines), out.String())
	}
	for i, l := range lines {
		if got := strings.Contains(l, `"user_message_uuid":"u-1"`) && strings.Contains(l, `"user_message_uuids":["u-1"]`); got != want[i] {
			t.Errorf("line %d named %v, want %v: %s", i, got, want[i], l)
		}
		if got := strings.Contains(l, `"owed_rows":[]`); got != (i == 0 || i == 8) {
			t.Errorf("line %d owed_rows %v: %s", i, got, l)
		}
	}
}
