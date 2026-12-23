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

// goalFake answers the calls of a print-mode /goal run.
func goalFake(goal map[string]any, setTurn string) *daemonlink.FakeLink {
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	f.CallFn = func(method string, params, result any) error {
		var v any
		switch method {
		case "session.goal.set":
			p := params.(map[string]any)
			v = map[string]any{"condition": p["condition"], "turn_id": setTurn}
		case "session.goal.get":
			v = map[string]any{"goal": goal}
		case "session.goal.clear":
			v = map[string]any{"cleared": goal != nil}
		default:
			v = map[string]any{}
		}
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, result)
	}
	return f
}

// D349-24 (found apart): `sxh -p "/goal <condition>"` sets the goal and
// runs its first turn; while the evaluator finds it unmet, the goal's
// continuation is the run's next turn (stream-json: Claude Code's
// "Stop hook feedback" user message); one result ends the run, with
// the last answer and num_turns counting the continuation (Claude Code
// 2.1.351, live, captures/cc-2.1.351/r3-dmn/goal-p.txt).
func TestPrintGoalFollowsContinuations(t *testing.T) {
	turnEv := func(f *daemonlink.FakeLink, id, typ, status, trigger string) state.Event {
		e := f.Event(typ, map[string]any{"turn_id": id, "status": status})
		e.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: status, Metadata: map[string]string{"source": "system", "trigger": trigger}}
		return e
	}
	text := func(f *daemonlink.FakeLink, turn, item, s string) state.Event {
		e := f.Event("message.created", map[string]any{"item_id": item, "turn_id": turn, "type": state.ItemAssistant})
		e.Item = &state.Item{ID: item, SessionID: "ses-1", TurnID: turn, Type: state.ItemAssistant, Content: []byte(`{"text":"` + s + `"}`), Seq: e.Sequence}
		return e
	}
	const cond = "the file done.txt exists"
	for _, format := range []string{"", formatJSON, formatStreamJSON} {
		f := goalFake(nil, "turn-1")
		var out, errw bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: format, cc: newCCOut("ses-1")}
		done := make(chan int, 1)
		go func() { done <- r.run(context.Background(), "/goal "+cond, make(chan os.Signal)) }()
		for len(f.CallsTo("session.goal.set")) == 0 || !f.Streaming() {
			time.Sleep(time.Millisecond)
		}
		f.Emit(f.Event("goal.set", map[string]any{"session_id": "ses-1", "condition": cond}),
			turnEv(f, "turn-1", "turn.started", state.TurnRunning, "goal_start"), text(f, "turn-1", "it-1", "Starting."),
			turnEv(f, "turn-1", "turn.completed", state.TurnCompleted, "goal_start"))
		time.Sleep(50 * time.Millisecond)
		select {
		case <-done:
			t.Fatalf("%q: the run ended before the goal's evaluation: %s", format, out.String())
		default:
		}
		f.Emit(f.Event("goal.evaluated", map[string]any{"condition": cond, "met": false, "reason": "done.txt does not exist yet"}),
			turnEv(f, "turn-2", "turn.queued", state.TurnQueued, "goal_continue"))
		f.Emit(turnEv(f, "turn-2", "turn.started", state.TurnRunning, "goal_continue"), text(f, "turn-2", "it-2", "Now done."),
			turnEv(f, "turn-2", "turn.completed", state.TurnCompleted, "goal_continue"),
			f.Event("goal.evaluated", map[string]any{"condition": cond, "met": true, "reason": "created"}),
			f.Event("goal.achieved", map[string]any{"condition": cond, "reason": "created"}))
		var code int
		select {
		case code = <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%q: the run did not end", format)
		}
		if code != exitOK {
			t.Errorf("%q: code %d", format, code)
		}
		switch format {
		case "":
			if out.String() != "Now done.\n" {
				t.Errorf("text: %q", out.String())
			}
		case formatJSON:
			var res map[string]any
			if err := json.Unmarshal(out.Bytes(), &res); err != nil || res["result"] != "Now done." || res["num_turns"] != 2.0 {
				t.Errorf("json: %v %s", err, out.String())
			}
		default:
			lines := ndjson(t, out.String())
			if got := kinds(lines); got != "system/init assistant assistant user assistant result/success" {
				t.Fatalf("stream-json: %s", got)
			}
			local := lines[1]
			run, _ := local["local_command_run"].(map[string]any)
			if run["command"] != "goal" || run["args"] != cond || local["local_command_source"] != "<local-command-stdout>Goal set: "+cond+"</local-command-stdout>" {
				t.Errorf("local command message: %v", local)
			}
			fb := lines[3]
			msg := fb["message"].(map[string]any)
			blocks := msg["content"].([]any)
			if hf, _ := fb["hook_feedback"].(map[string]any); fb["isSynthetic"] != true || fb["goal_not_met"] != true || hf["event"] != "Stop" || hf["text_at"] != float64(20) || blocks[0].(map[string]any)["text"] != "Stop hook feedback:\n["+cond+"]: done.txt does not exist yet" {
				t.Errorf("feedback: %v", fb)
			}
		}
	}
}

// --max-turns counts the goal's continuation (Claude Code 2.1.351: two
// model calls, then error_max_turns with num_turns 3; text prints the
// error on stdout without a newline); the continuation is cancelled.
func TestPrintGoalMaxTurns(t *testing.T) {
	for _, format := range []string{"", formatJSON} {
		f := goalFake(nil, "turn-1")
		var out, errw bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: format, cc: newCCOut("ses-1"), maxTurns: 1}
		done := make(chan int, 1)
		go func() { done <- r.run(context.Background(), "/goal x", make(chan os.Signal)) }()
		for len(f.CallsTo("session.goal.set")) == 0 || !f.Streaming() {
			time.Sleep(time.Millisecond)
		}
		ev := func(id, typ, status, trigger string) state.Event {
			e := f.Event(typ, map[string]any{"turn_id": id, "status": status})
			e.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: status, Metadata: map[string]string{"source": "system", "trigger": trigger}}
			return e
		}
		f.Emit(f.Event("goal.set", map[string]any{"condition": "x"}), ev("turn-1", "turn.started", state.TurnRunning, "goal_start"),
			f.Event("usage.recorded", map[string]any{"turn_id": "turn-1", "output_tokens": 1, "stop_reason": "end_turn"}),
			ev("turn-1", "turn.completed", state.TurnCompleted, "goal_start"),
			f.Event("goal.evaluated", map[string]any{"met": false, "reason": "no"}),
			ev("turn-2", "turn.queued", state.TurnQueued, "goal_continue"))
		var code int
		select {
		case code = <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%q: the run did not end", format)
		}
		if code != exitError || len(f.CallsTo("turn.cancel")) == 0 {
			t.Errorf("%q: code %d, calls %v", format, code, f.Calls())
		}
		if errw.Len() != 0 {
			t.Errorf("%q: stderr %q", format, errw.String())
		}
		if format == "" {
			if out.String() != "Error: Reached max turns (1)" {
				t.Errorf("text: %q", out.String())
			}
			continue
		}
		var res map[string]any
		if err := json.Unmarshal(out.Bytes(), &res); err != nil || res["subtype"] != "error_max_turns" || res["num_turns"] != 2.0 {
			t.Errorf("json: %v %s", err, out.String())
		}
	}
}

// `-p "/goal"`, `/goal clear` and a too long condition answer as
// Claude Code 2.1.351 (live).
func TestPrintGoalLocalAnswers(t *testing.T) {
	active := map[string]any{"condition": "c", "evaluations": 2, "last_reason": "missing"}
	for _, c := range []struct {
		goal map[string]any
		args string
		want string
	}{
		{nil, "", "No goal set. Usage: `/goal <condition>`"},
		{nil, "clear", "No goal set"},
		{active, "stop", "Goal cleared: c"},
		{active, "", "Goal active: c (2 turns)\nLast check: missing"},
		{map[string]any{"condition": "c"}, "", "Goal active: c (not yet evaluated)"},
		{nil, strings.Repeat("é", 4001), "Goal condition is limited to 4000 characters (got 4001)"},
	} {
		r := headlessRun{link: goalFake(c.goal, "turn-1"), sid: "ses-1", out: &bytes.Buffer{}, errw: &bytes.Buffer{}}
		out := r.printGoal(context.Background(), c.args)
		if !out.handled || out.text != c.want {
			t.Errorf("%q: %+v, want %q", c.args, out, c.want)
		}
	}
}

// A goal check that gives no verdict ends the run: nothing asks again in
// print mode (Claude Code 2.1.354, live, xslash_goal_finish_it).
func TestPrintGoalEndsWithoutVerdict(t *testing.T) {
	for payload, want := range map[string]bool{`{"met":false,"error":"evaluator answer is not a verdict"}`: true, `{"met":false,"reason":"not yet"}`: false} {
		g := goalFollow{condition: "x"}
		g.event(state.Event{Type: "goal.evaluated", Payload: json.RawMessage(payload)})
		if g.ended != want {
			t.Errorf("%s: ended %v", payload, g.ended)
		}
	}
}
