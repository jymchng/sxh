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

// HEAD-20: -p waits for the session's background agent, as Claude Code
// 2.1.339 does: the first result after the launch turn, then the
// notification turn with its own init and result (text: both texts,
// a blank line apart; json: the last result only).
func TestHeadlessWaitsForBackground(t *testing.T) {
	old := bgWaitGrace
	bgWaitGrace = 50 * time.Millisecond
	defer func() { bgWaitGrace = old }()
	turnOf := func(f *daemonlink.FakeLink, id, typ, status string) state.Event {
		e := f.Event(typ, map[string]any{"turn_id": id, "status": status})
		e.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: status}
		return e
	}
	text := func(f *daemonlink.FakeLink, turn, item, s string) state.Event {
		e := f.Event("message.created", map[string]any{"item_id": item, "turn_id": turn, "type": state.ItemAssistant})
		e.Item = &state.Item{ID: item, SessionID: "ses-1", TurnID: turn, Type: state.ItemAssistant, Content: []byte(`{"text":"` + s + `"}`), Seq: e.Sequence}
		return e
	}
	for _, format := range []string{"", formatJSON, formatStreamJSON} {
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
			text(f, "turn-1", "it-1", "Started."), turnOf(f, "turn-1", "turn.completed", state.TurnCompleted))
		time.Sleep(4 * bgWaitGrace) // the agent runs: the run waits
		select {
		case <-done:
			t.Fatalf("%q: the run ended while the agent ran: %s", format, out.String())
		default:
		}
		f.Emit(f.Event("subagent.completed", map[string]any{"child_session_id": "ses-c", "call_id": "c1", "status": "completed"}),
			turnOf(f, "turn-2", "turn.started", state.TurnRunning), text(f, "turn-2", "it-2", "Done."),
			turnOf(f, "turn-2", "turn.completed", state.TurnCompleted))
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
			if out.String() != "Started.\n\nDone.\n" {
				t.Errorf("text: %q", out.String())
			}
		case formatJSON:
			var res map[string]any
			if err := json.Unmarshal(out.Bytes(), &res); err != nil || res["result"] != "Done." || res["result_index"] != 1.0 {
				t.Errorf("json: %v %s", err, out.String())
			}
		default:
			got := kinds(ndjson(t, out.String()))
			if strings.Count(got, "system/init") != 2 || strings.Count(got, "result/success") != 2 || !strings.HasSuffix(got, "assistant result/success") {
				t.Errorf("stream-json: %s", got)
			}
		}
		if strings.Contains(errw.String(), "keeps running") {
			t.Errorf("%q: stderr %q", format, errw.String())
		}
	}
}

// HEAD-06: the wait ends after CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS
// without activity; what still runs is named on stderr.
func TestHeadlessBackgroundWaitCeiling(t *testing.T) {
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
	f.Emit(started, f.Event("subagent.started", map[string]any{"child_session_id": "ses-c", "call_id": "c1", "turn_id": "turn-1", "description": "Look", "background": true}), completed)
	select {
	case code := <-done:
		if code != exitOK || !strings.Contains(errw.String(), "keeps running in sxh-daemon") {
			t.Errorf("code %d stderr %q", code, errw.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait did not end at the ceiling")
	}
}
