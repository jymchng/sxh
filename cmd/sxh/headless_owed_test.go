package main

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// A run whose background work ended and whose notification's turn has
// run ends at once, however long the grace (Claude Code 2.1.358, live: 20
// ms after the last result; sxh sat out its 2 s).
func TestHeadlessEndsOnceNoticed(t *testing.T) {
	old := bgWaitGrace
	bgWaitGrace = time.Hour
	defer func() { bgWaitGrace = old }()
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	var out, errw bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, cc: newCCOut("ses-1"), waitBackground: true}
	turnOf := func(id, typ, status string, meta map[string]string) state.Event {
		e := f.Event(typ, map[string]any{"turn_id": id, "status": status})
		e.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: status, Metadata: meta}
		return e
	}
	done := make(chan int, 1)
	go func() { done <- r.run(context.Background(), "start it", make(chan os.Signal)) }()
	for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
		time.Sleep(time.Millisecond)
	}
	f.Emit(turnOf("turn-1", "turn.started", state.TurnRunning, nil),
		f.Event("process.started", map[string]any{"process_id": "prc_1", "command": "make", "started_by": "agent", "notify_on_exit": true}),
		turnOf("turn-1", "turn.completed", state.TurnCompleted, nil))
	f.Emit(f.Event("process.exited", map[string]any{"process_id": "prc_1", "exit_code": 0, "reason": "exited"}))
	select {
	case <-done:
		t.Fatal("the run ended before the notification's turn")
	case <-time.After(300 * time.Millisecond):
	}
	notice := map[string]string{"trigger": "process_exit", "process_id": "prc_1"}
	f.Emit(turnOf("turn-2", "turn.started", state.TurnRunning, notice), turnOf("turn-2", "turn.completed", state.TurnCompleted, notice))
	select {
	case code := <-done:
		if code != exitOK {
			t.Errorf("code %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run waited although every notification had come")
	}
}

func TestOwedNotices(t *testing.T) {
	type ev struct {
		typ     string
		payload map[string]any
		meta    map[string]string
	}
	exit := func(id string) ev { return ev{"process.exited", map[string]any{"process_id": id}, nil} }
	turn := func(typ string, meta map[string]string) ev {
		return ev{typ, map[string]any{"turn_id": "t" + meta["process_id"] + meta["mcp_task_id"] + meta["child_session_id"]}, meta}
	}
	proc := func(id, trigger string) map[string]string {
		return map[string]string{"process_id": id, "trigger": trigger}
	}
	for _, c := range []struct {
		name    string
		evs     []ev
		settled bool
	}{
		{"nothing ended", nil, true},
		{"ended", []ev{exit("p1")}, false},
		{"its notice waits in the queue", []ev{exit("p1"), turn("turn.queued", proc("p1", "process_exit"))}, true},
		{"one of two", []ev{exit("p1"), exit("p2"), turn("turn.started", proc("p1", "process_exit"))}, false},
		{"a check-in is not its end", []ev{turn("turn.started", proc("p1", "process_checkin")), exit("p1")}, false},
		{"stopped at its time limit", []ev{exit("p1"), turn("turn.started", proc("p1", "process_deadline"))}, true},
		{"it does not notify", []ev{{"process.started", map[string]any{"process_id": "p1", "notify_on_exit": false}, nil}, exit("p1")}, true},
		{"a monitor's command", []ev{{"process.started", map[string]any{"process_id": "p1", "started_by": "monitor"}, nil}, exit("p1")}, true},
		{"an MCP call", []ev{{"mcp.task_ended", map[string]any{"task_id": "m1", "status": "completed"}, nil}}, false},
		{"its notice", []ev{{"mcp.task_ended", map[string]any{"task_id": "m1"}, nil}, turn("turn.started", map[string]string{"mcp_task_id": "m1", "trigger": "mcp_task"})}, true},
		{"a workflow", []ev{{"workflow.ended", map[string]any{"task_id": "w1"}, nil}}, false},
		{"an agent that waits", []ev{turn("turn.started", map[string]string{"child_session_id": "c1", "trigger": "task_notification", "status": "waiting"}),
			{"subagent.completed", map[string]any{"child_session_id": "c1"}, nil}}, false},
		{"a foreground agent", []ev{{"subagent.started", map[string]any{"child_session_id": "c1", "background": false}, nil}, {"subagent.completed", map[string]any{"child_session_id": "c1"}, nil}}, true},
		{"one sent to the background", []ev{{"subagent.started", map[string]any{"child_session_id": "c1", "background": false}, nil}, {"subagent.backgrounded", map[string]any{"child_session_id": "c1"}, nil},
			{"subagent.completed", map[string]any{"child_session_id": "c1"}, nil}}, false},
		{"an agent team", []ev{{"subagent.started", map[string]any{"child_session_id": "c1", "teammate": true, "background": true}, nil}}, false},
	} {
		s := state.New()
		s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
		f := daemonlink.NewFake()
		o := &owedNotices{}
		for _, x := range c.evs {
			e := f.Event(x.typ, x.payload)
			if x.meta != nil {
				id, _ := x.payload["turn_id"].(string)
				e.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: state.TurnRunning, Metadata: x.meta}
			}
			s.Apply(e)
			o.note(s, e)
		}
		if got := o.settled(); got != c.settled {
			t.Errorf("%s: settled %v", c.name, got)
		}
	}
	if (*owedNotices)(nil).settled() {
		t.Error("nil settles nothing")
	}
}
