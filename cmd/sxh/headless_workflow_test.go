package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// wfRun starts a print run whose first turn launched a dynamic workflow
// and ended while it runs.
func wfRun(t *testing.T, format string, sigs chan os.Signal) (f *daemonlink.FakeLink, out, errw *bytes.Buffer, done chan int, turn func(id, text string) []state.Event) {
	t.Helper()
	old := bgWaitGrace
	bgWaitGrace = 50 * time.Millisecond
	t.Cleanup(func() { bgWaitGrace = old })
	f = daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	out, errw = &bytes.Buffer{}, &bytes.Buffer{}
	r := headlessRun{link: f, sid: "ses-1", out: out, errw: errw, format: format, cc: newCCOut("ses-1"), waitBackground: true}
	turnOf := func(id, typ, status string) state.Event {
		e := f.Event(typ, map[string]any{"turn_id": id, "status": status})
		e.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: status}
		return e
	}
	turn = func(id, text string) []state.Event {
		e := f.Event("message.created", map[string]any{"item_id": "it-" + id, "turn_id": id, "type": state.ItemAssistant})
		e.Item = &state.Item{ID: "it-" + id, SessionID: "ses-1", TurnID: id, Type: state.ItemAssistant, Content: []byte(`{"text":"` + text + `"}`), Seq: e.Sequence}
		return []state.Event{turnOf(id, "turn.started", state.TurnRunning), e, turnOf(id, "turn.completed", state.TurnCompleted)}
	}
	done = make(chan int, 1)
	go func() { done <- r.run(context.Background(), "start it", sigs) }()
	for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
		time.Sleep(time.Millisecond)
	}
	f.Emit(append([]state.Event{f.Event("workflow.started", map[string]any{"task_id": "w1", "call_id": "c1", "name": "w", "description": "probe wf", "status": "running"})},
		turn("turn-1", "lead done")...)...)
	time.Sleep(4 * bgWaitGrace)
	select {
	case <-done:
		t.Fatalf("%q: the run ended while the workflow ran: %s", format, out.String())
	default:
	}
	return f, out, errw, done, turn
}

func ended(t *testing.T, done chan int) int {
	t.Helper()
	select {
	case code := <-done:
		return code
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not end")
	}
	return 0
}

// -p waits for a running dynamic workflow and runs the turn of its
// notification, however it ended (Claude Code 2.1.354, captures/
// cc-2.1.354/print/workflow-*.txt); stream-json holds the first result
// until then.
func TestHeadlessWaitsForWorkflow(t *testing.T) {
	for _, status := range []string{"completed", "failed", "killed"} {
		for _, format := range []string{"", formatJSON, formatStreamJSON} {
			f, out, errw, done, turn := wfRun(t, format, make(chan os.Signal))
			f.Emit(append([]state.Event{f.Event("workflow.ended", map[string]any{"task_id": "w1", "status": status, "error": "boom"})}, turn("turn-2", "wf reported")...)...)
			if code := ended(t, done); code != exitOK {
				t.Errorf("%s %q: code %d", status, format, code)
			}
			switch format {
			case "":
				if out.String() != "lead done\n\nwf reported\n" {
					t.Errorf("text: %q", out.String())
				}
			case formatJSON:
				var res map[string]any
				if err := json.Unmarshal(out.Bytes(), &res); err != nil || res["result"] != "wf reported" {
					t.Errorf("json: %v %s", err, out.String())
				}
			default:
				if got := kinds(ndjson(t, out.String())); !strings.HasSuffix(got, "assistant result/success result/success") {
					t.Errorf("stream-json: %s", got)
				}
			}
			if errw.Len() > 0 {
				t.Errorf("%s %q: stderr %q", status, format, errw.String())
			}
		}
	}
}

// The wait for a workflow ends at the ceiling and at a signal, as for
// other background work; what keeps running is named.
func TestHeadlessWorkflowWaitEnds(t *testing.T) {
	t.Run("ceiling", func(t *testing.T) {
		t.Setenv("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS", "600")
		_, _, errw, done, _ := wfRun(t, "", make(chan os.Signal))
		if code := ended(t, done); code != exitOK || !strings.Contains(errw.String(), "1 workflow keeps running in sxh-daemon: probe wf") {
			t.Errorf("code %d stderr %q", code, errw.String())
		}
	})
	for sig, want := range map[os.Signal]int{syscall.SIGINT: exitOK, syscall.SIGTERM: exitTerminated} {
		sigs := make(chan os.Signal, 1)
		_, out, _, done, _ := wfRun(t, "", sigs)
		sigs <- sig
		if code := ended(t, done); code != want || out.String() != "lead done\n" {
			t.Errorf("%v: code %d out %q", sig, code, out.String())
		}
	}
	if got := bgWaitLine([]bgItem{{"w1", "workflow", "probe wf"}}, false); got != `Waiting for background work to finish (workflow "probe wf"). Press Ctrl+C to exit now.` {
		t.Error(got)
	}
}
