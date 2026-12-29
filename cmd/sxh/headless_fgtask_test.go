package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/events"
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
	r.fgEnd("c1", false, false)
	if got := lines(); len(got) != 0 {
		t.Errorf("a short command: %v", got)
	}
	// One started in the background is no foreground task.
	begin("c2", `{"command":"sleep 9","run_in_background":true}`)
	if len(r.cc.fg.byCall) != 0 {
		t.Error("a run_in_background call is watched as a foreground command")
	}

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
	r.fgEnd("c3", false, false)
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
	r.fgEnd("c4", true, false)
	if got := lines(); len(got) != 2 || got[0]["description"] != "sleep 4; exit 3" || got[1]["status"] != "failed" {
		t.Errorf("a command that fails: %v", got)
	}
	begin("c5", `{"command":"sleep 60"}`)
	r.fgDue(<-r.cc.fg.due)
	lines()
	r.fgEnd("c5", false, true)
	if got := lines(); len(got) != 0 {
		t.Errorf("a command moved to the background: %v", got)
	}
}
