package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-122 (a-stream-sequence-oddbash): a Bash command that runs in the
// foreground past fgTaskAfter has a task_started line, and a
// task_notification before its result; a shorter one has neither
// (Claude Code 2.1.358, live, parity run oddbash). The test waits for
// the timer itself, so it does not depend on the machine's speed.
func TestForegroundCommandTaskLines(t *testing.T) {
	old := fgTaskAfter
	t.Cleanup(func() { fgTaskAfter = old })
	var out bytes.Buffer
	r := headlessRun{out: &out, errw: io.Discard, sid: "s", format: formatStreamJSON, cc: newCCOut("s")}
	r.cc.initDone = true
	lines := func() []map[string]any {
		var got []map[string]any
		for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) == nil {
				got = append(got, m)
			}
		}
		out.Reset()
		return got
	}
	begin := func(id, input string) {
		r.cc.calls[id] = ccCall{name: "Bash", input: json.RawMessage(input)}
		r.ccEvent(state.New(), state.Event{Envelope: events.Envelope{Type: "agent.progress",
			Payload: []byte(`{"phase":"tool_call","tool":"Bash","turn_id":"t","call_id":"` + id + `"}`)}}, "t")
	}

	// A command that ends first: no line.
	fgTaskAfter = time.Hour
	begin("c1", `{"command":"true"}`)
	r.fgEnd("c1", false)
	if got := lines(); len(got) != 0 {
		t.Errorf("a short command: %v", got)
	}
	// One started in the background is no foreground task.
	r.cc.calls["c2"] = ccCall{name: "Bash", input: json.RawMessage(`{"command":"sleep 9","run_in_background":true}`)}
	r.ccEvent(state.New(), state.Event{Envelope: events.Envelope{Type: "agent.progress",
		Payload: []byte(`{"phase":"tool_call","tool":"Bash","turn_id":"t","call_id":"c2","background":true}`)}}, "t")
	if len(r.cc.fg.byCall) != 0 {
		t.Error("a run_in_background call is watched as a foreground command")
	}
	// The call's announcement before its stored item (the two are not
	// ordered): the description is read when the line is written.
	fgTaskAfter = time.Millisecond
	r.ccEvent(state.New(), state.Event{Envelope: events.Envelope{Type: "agent.progress",
		Payload: []byte(`{"phase":"tool_call","tool":"Bash","turn_id":"t","call_id":"c0"}`)}}, "t")
	r.cc.calls["c0"] = ccCall{name: "Bash", input: json.RawMessage(`{"command":"sleep 4","description":"Late item"}`)}
	r.fgDue(<-r.cc.fg.due)
	if got := lines(); len(got) != 1 || got[0]["description"] != "Late item" {
		t.Errorf("a call announced before its item: %v", got)
	}
	r.fgEnd("c0", false)
	lines()

	// A long one: task_started when the time has passed, the
	// notification at its end.
	fgTaskAfter = time.Millisecond
	begin("c3", `{"command":"sleep 5","description":"Wait"}`)
	r.fgDue(<-r.cc.fg.due)
	got := lines()
	if len(got) != 1 || got[0]["subtype"] != "task_started" || got[0]["tool_use_id"] != "c3" || got[0]["description"] != "Wait" ||
		got[0]["is_backgrounded"] != false || got[0]["task_type"] != "local_bash" || got[0]["task_id"] != got[0]["run_id"] {
		t.Fatalf("task_started: %v", got)
	}
	id := got[0]["task_id"].(string)
	if len(id) != 9 || id[0] != 'b' {
		t.Errorf("task id %q, want b and eight characters", id)
	}
	r.fgEnd("c3", false)
	got = lines()
	if len(got) != 1 || got[0]["subtype"] != "task_notification" || got[0]["status"] != "completed" || got[0]["summary"] != "Wait" ||
		got[0]["task_id"] != id || got[0]["tool_use_id"] != "c3" {
		t.Fatalf("task_notification: %v", got)
	}
	if f, ok := got[0]["output_file"]; !ok || f != "" {
		t.Errorf("output_file: %v, want an empty string", got[0]["output_file"])
	}
	if _, ok := got[0]["duration_ms"]; !ok {
		t.Error("no duration_ms")
	}

	// One that fails (the description is its command), and one that
	// went on in the background: its own lines follow, no notification
	// here.
	begin("c4", `{"command":"sleep 4; exit 3"}`)
	r.fgDue(<-r.cc.fg.due)
	r.fgEnd("c4", true)
	if got := lines(); len(got) != 2 || got[0]["description"] != "sleep 4; exit 3" || got[1]["status"] != "failed" {
		t.Errorf("a command that fails: %v", got)
	}
	begin("c5", `{"command":"sleep 60"}`)
	r.ccEvent(state.New(), state.Event{Envelope: events.Envelope{Type: "tool.output",
		Payload: []byte(`{"call_id":"c5","stream":"stdout","chunk":"","process_id":"prc_5"}`)}}, "t")
	r.fgDue(<-r.cc.fg.due)
	if got := lines(); len(got) != 1 || got[0]["task_id"] != "prc_5" {
		t.Errorf("the task of a command whose process is known: %v", got)
	}
	if !r.fgMoved("c5", "prc_5") {
		t.Error("a command that moves to the background under its task's id is not known")
	}
	r.fgEnd("c5", false)
	if got := lines(); len(got) != 0 {
		t.Errorf("a command moved to the background: %v", got)
	}
	// The process told before the call is seen to run.
	fgTaskAfter = time.Millisecond
	r.fgProcess("c7", "prc_7")
	begin("c7", `{"command":"sleep 5"}`)
	r.fgDue(<-r.cc.fg.due)
	r.fgEnd("c7", false)
	if got := lines(); len(got) != 2 || got[0]["task_id"] != "prc_7" || got[1]["task_id"] != "prc_7" {
		t.Errorf("a process told first: %v", got)
	}
	// The daemon's word that a call runs, and its process, may come after
	// the call's result (a very short command on a busy machine): the
	// command is not begun again, which would write a task_started line
	// that nothing ends (seen live, oddbg7, 2026-12-29).
	r.cc.calls["c8"] = ccCall{name: "Bash", input: json.RawMessage(`{"command":"A=1 &"}`)}
	r.fgEnd("c8", false)
	begin("c8", `{"command":"A=1 &"}`)
	r.fgProcess("c8", "prc_8")
	r.fgBegin("c5", false) // moved to the background above
	if len(r.cc.fg.byCall) != 0 || len(r.cc.fg.process) != 0 {
		t.Errorf("an ended command is watched again: %v %v", r.cc.fg.byCall, r.cc.fg.process)
	}
	// Moved before three seconds, or by a daemon that does not tell the
	// process: its task starts then.
	fgTaskAfter = time.Hour
	begin("c6", `{"command":"sleep 60"}`)
	if r.fgMoved("c6", "prc_6") || len(r.cc.fg.byCall) != 0 {
		t.Error("a command moved to the background before its task was written")
	}
}

// OWN-122 (a-sdk-stream-sequence-sdk, sdk/foldint and sdk/requeue):
// --include-partial-messages writes the stream events of a tool call's
// block. Claude Code 2.1.358: message_start, content_block_start (the
// call with an empty input), content_block_delta (the whole input as
// an input_json_delta), the assistant message, content_block_stop,
// and after the last call of the response message_delta and
// message_stop.
func TestStreamJSONPartialToolCalls(t *testing.T) {
	link := daemonlink.NewFake()
	call := func(item, id, input string) state.Event {
		e := link.Event("message.created", map[string]any{"item_id": item, "turn_id": "turn-1", "type": state.ItemToolCall})
		e.Item = &state.Item{ID: item, SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall,
			Content: []byte(`{"call_id":"` + id + `","name":"Bash","arguments":` + input + `,"response_id":"it-r"}`)}
		return e
	}
	text := link.Event("message.created", map[string]any{"item_id": "it-t", "turn_id": "turn-1", "type": state.ItemAssistant})
	text.Item = &state.Item{ID: "it-t", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemAssistant, Content: []byte(`{"text":"hi","message_id":"msg_9"}`)}
	started := link.Event("message.started", map[string]any{"turn_id": "turn-1", "item_id": "it-r", "message_id": "msg_9",
		"usage": map[string]any{"input_tokens": 100, "output_tokens": 1}})
	for _, tc := range []struct {
		name   string
		events []state.Event
		want   string
	}{
		{"a response that is one call", []state.Event{started,
			link.Event("usage.recorded", map[string]any{"turn_id": "turn-1", "output_tokens": 10, "stop_reason": "tool_use", "tool_calls": 1}),
			call("it-1", "c1", `{"command":"sleep 3"}`)},
			"message_start content_block_start:tool_use:0 content_block_delta:input_json_delta:0 assistant content_block_stop:0 message_delta message_stop"},
		{"text and two calls", []state.Event{started,
			link.Event("message.delta", map[string]any{"item_id": "it-t", "turn_id": "turn-1", "delta": "hi"}),
			link.Event("usage.recorded", map[string]any{"turn_id": "turn-1", "output_tokens": 10, "stop_reason": "tool_use", "tool_calls": 2}),
			text, call("it-1", "c1", `{"command":"a"}`), call("it-2", "c2", `{"command":"b"}`)},
			"message_start content_block_start:text:0 content_block_delta:text_delta:0 assistant content_block_stop:0 " +
				"content_block_start:tool_use:1 content_block_delta:input_json_delta:1 assistant content_block_stop:1 " +
				"content_block_start:tool_use:2 content_block_delta:input_json_delta:2 assistant content_block_stop:2 message_delta message_stop"},
		{"a daemon that does not tell the calls", []state.Event{started,
			link.Event("usage.recorded", map[string]any{"turn_id": "turn-1", "output_tokens": 10, "stop_reason": "tool_use"}),
			call("it-1", "c1", `{"command":"a"}`)}, "assistant"},
	} {
		s := state.New()
		var out bytes.Buffer
		r := headlessRun{sid: "ses-1", out: &out, errw: io.Discard, format: formatStreamJSON, cc: newCCOut("ses-1"), partial: true}
		r.cc.initDone = true
		for _, e := range tc.events {
			s.Apply(e)
			r.ccEvent(s, e, "turn-1")
		}
		var got []string
		for _, m := range ndjson(t, out.String()) {
			ev, ok := m["event"].(map[string]any)
			if !ok {
				if m["type"] != "system" {
					got = append(got, m["type"].(string))
				}
				continue
			}
			if m["api_message_id"] != "msg_9" {
				t.Errorf("%s: api_message_id of %v", tc.name, m)
			}
			k := ev["type"].(string)
			switch k {
			case "content_block_start":
				b := ev["content_block"].(map[string]any)
				k += ":" + b["type"].(string)
				if in, isCall := b["input"].(map[string]any); b["type"] == "tool_use" && (!isCall || len(in) != 0 || b["name"] != "Bash" || b["id"] == nil) {
					t.Errorf("%s: the call's block starts as %v", tc.name, b)
				}
			case "content_block_delta":
				d := ev["delta"].(map[string]any)
				k += ":" + d["type"].(string)
				if pj, isCall := d["partial_json"].(string); d["type"] == "input_json_delta" && (!isCall || !strings.HasPrefix(pj, `{"command":"`)) {
					t.Errorf("%s: input_json_delta %v", tc.name, d)
				}
			case "message_delta":
				if ev["delta"].(map[string]any)["stop_reason"] != "tool_use" {
					t.Errorf("%s: message_delta %v", tc.name, ev)
				}
			}
			if i, ok := ev["index"].(float64); ok {
				k += fmt.Sprintf(":%d", int(i))
			}
			got = append(got, k)
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", tc.name, g, tc.want)
		}
	}
}

// OWN-122 (a-sdk-stream-sequence-sdk, sdk/join and sdk/requeue): the
// first request of a queued turn announced while the run is still on
// the turn before has its system/status "requesting" line once the run
// took the turn up, before anything else of it.
func TestRequestingOfATurnNotYetTakenUp(t *testing.T) {
	link := daemonlink.NewFake()
	s := state.New()
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: io.Discard, format: formatStreamJSON, cc: newCCOut("ses-1"), partial: true,
		caps: daemonlink.Capabilities{Features: map[string]bool{"model_requesting": true}}}
	r.cc.initDone = true
	early := link.Event("model.requesting", map[string]any{"turn_id": "turn-2", "iteration": 1})
	r.ccEvent(s, early, "turn-1")
	r.ccEvent(s, link.Event("agent.progress", map[string]any{"turn_id": "turn-1", "phase": "x"}), "turn-1")
	if out.Len() != 0 {
		t.Fatalf("the run is on the turn before: %s", out.String())
	}
	r.ccEvent(s, link.Event("message.delta", map[string]any{"item_id": "it-1", "turn_id": "turn-2", "delta": "hi"}), "turn-2")
	got := ndjson(t, out.String())
	if len(got) < 2 || got[0]["subtype"] != "status" || got[0]["status"] != "requesting" || got[1]["type"] != "stream_event" {
		t.Fatalf("lines of the turn taken up: %v", got)
	}
	out.Reset()
	// Announced when the turn is the run's: once, as before.
	r.ccEvent(s, link.Event("model.requesting", map[string]any{"turn_id": "turn-2", "iteration": 2}), "turn-2")
	r.ccEvent(s, link.Event("agent.progress", map[string]any{"turn_id": "turn-2", "phase": "x"}), "turn-2")
	if got := ndjson(t, out.String()); len(got) != 1 || got[0]["status"] != "requesting" {
		t.Errorf("a request of the run's turn: %v", got)
	}
}

// OWN-122: a turn the daemon started from its queue made its first
// request before the run read its events; the status line is written at
// the turn's first sign, and not again if the announcement still comes.
func TestRequestingOfAnAdoptedTurn(t *testing.T) {
	link := daemonlink.NewFake()
	s := state.New()
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: io.Discard, format: formatStreamJSON, cc: newCCOut("ses-1"), partial: true,
		caps: daemonlink.Capabilities{Features: map[string]bool{"model_requesting": true}}}
	r.cc.initDone = true
	r.cc.adoptedTurn = "turn-2"
	count := func() int {
		n := 0
		for _, m := range ndjson(t, out.String()) {
			if m["subtype"] == "status" && m["status"] == "requesting" {
				n++
			}
		}
		return n
	}
	r.ccEvent(s, link.Event("turn.started", map[string]any{"turn_id": "turn-2"}), "turn-2")
	if count() != 1 {
		t.Fatalf("the first sign of an adopted turn: %s", out.String())
	}
	r.ccEvent(s, link.Event("model.requesting", map[string]any{"turn_id": "turn-2", "iteration": 1}), "turn-2")
	if count() != 1 {
		t.Fatalf("its announcement after the line: %s", out.String())
	}
	r.ccEvent(s, link.Event("model.requesting", map[string]any{"turn_id": "turn-2", "iteration": 2}), "turn-2")
	if count() != 2 {
		t.Fatalf("the turn's second request: %s", out.String())
	}
}

// OWN-122 (a-sdk-stream-sequence-sdk, sdk/rewind): the background
// commands a rewind with replaces_restart ends have their lines before
// the request's response: task_updated (killed), task_notification
// (stopped, the command's description) and background_tasks_changed
// with the tasks left (Claude Code 2.1.358, live).
func TestRewindWritesTheLinesOfTheCommandsItStops(t *testing.T) {
	link := daemonlink.NewFake()
	var stoppedIDs []string
	link.CallFn = func(method string, params, result any) error {
		switch method {
		case "process.list":
			return json.Unmarshal([]byte(`{"processes":[
				{"id":"prc_1","turn_id":"turn-2","call_id":"c1","name":"Sleep in the background","command":"sleep 30","log_path":"/x/prc_1.log","started_at":"2026-12-29T10:00:00Z"},
				{"id":"prc_0","turn_id":"turn-1","command":"sleep 99","started_at":"2026-12-29T09:00:00Z"}]}`), result)
		case "process.stop":
			p := params.(map[string]any)
			if p["notice"] != false {
				t.Errorf("process.stop params: %v", p)
			}
			stoppedIDs = append(stoppedIDs, p["process_id"].(string))
			return json.Unmarshal([]byte(`{"id":"prc_1","turn_id":"turn-2","call_id":"c1","name":"Sleep in the background","command":"sleep 30","log_path":"/x/prc_1.log","runtime_ms":47,"started_at":"2026-12-29T10:00:00Z"}`), result)
		}
		return nil
	}
	var out bytes.Buffer
	c := &sdkCtl{link: link, sid: "ses-1", out: &out}
	c.stopProcessesOf(context.Background(), []sdkTurnLines{{user: "u2", turn: "turn-2"}})
	if len(stoppedIDs) != 1 || stoppedIDs[0] != "prc_1" {
		t.Fatalf("stopped: %v, want the removed turn's command only", stoppedIDs)
	}
	got := ndjson(t, out.String())
	if len(got) != 3 {
		t.Fatalf("lines: %v", got)
	}
	if got[0]["subtype"] != "task_updated" || got[0]["task_id"] != "prc_1" || got[0]["patch"].(map[string]any)["status"] != "killed" {
		t.Errorf("task_updated: %v", got[0])
	}
	if n := got[1]; n["subtype"] != "task_notification" || n["status"] != "stopped" || n["summary"] != "Sleep in the background" ||
		n["tool_use_id"] != "c1" || n["output_file"] != "/x/prc_1.log" || n["duration_ms"] != float64(47) {
		t.Errorf("task_notification: %v", n)
	}
	tasks, _ := got[2]["tasks"].([]any)
	if got[2]["subtype"] != "background_tasks_changed" || len(tasks) != 1 || tasks[0].(map[string]any)["task_id"] != "prc_0" {
		t.Errorf("background_tasks_changed: %v", got[2])
	}
	// The run that follows the session between two turns reads the
	// command's end too, and writes nothing more for it (sdk/rewind
	// showed the three lines twice).
	if !c.endedByRewind("prc_1") || c.endedByRewind("prc_0") {
		t.Errorf("ended by the rewind: prc_1 %v, prc_0 %v", c.endedByRewind("prc_1"), c.endedByRewind("prc_0"))
	}
	out.Reset()
	r := headlessRun{link: link, sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1"), sdk: c}
	s := state.New()
	started := link.Event("process.started", map[string]any{"process_id": "prc_1", "command": "sleep 30", "call_id": "c1", "turn_id": "turn-2"})
	s.Apply(started)
	r.ccTask(s, started)
	out.Reset()
	exited := link.Event("process.exited", map[string]any{"process_id": "prc_1", "signal": "terminated"})
	s.Apply(exited)
	r.ccTask(s, exited)
	if strings.Contains(out.String(), "task_updated") || strings.Contains(out.String(), "task_notification") {
		t.Errorf("the command's end is written again: %s", out.String())
	}
}
