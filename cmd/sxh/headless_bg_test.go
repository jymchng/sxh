package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// HEAD-06: the headless exit names the background work left running.
func TestBackgroundNote(t *testing.T) {
	s := state.New()
	if got := backgroundNote(s, "ses_1"); got != "" {
		t.Fatalf("nothing running: %q", got)
	}
	seq := int64(0)
	apply := func(typ string, payload map[string]any) {
		seq++
		b, _ := json.Marshal(payload)
		s.Apply(state.Event{Envelope: events.Envelope{ID: fmt.Sprint("evt_", seq), Type: typ, Version: 1, SessionID: "ses_1", Sequence: seq, Payload: b}})
	}
	apply("process.started", map[string]any{"process_id": "prc_1", "command": "npm run dev", "started_by": "agent"})
	if got, want := backgroundNote(s, "ses_1"), "sxh: 1 process keeps running in sxh-daemon: npm run dev · sxh --resume ses_1"; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	apply("process.started", map[string]any{"process_id": "prc_2", "command": "tail -f x", "name": "log tail"})
	apply("subagent.started", map[string]any{"child_session_id": "ses_c", "call_id": "c1", "turn_id": "t1", "description": "Review the diff", "subagent_type": "Explore", "background": true, "run": 1})
	got := backgroundNote(s, "ses_1")
	for _, want := range []string{"2 processes and 1 agent keep running in sxh-daemon", "npm run dev, log tail, Review the diff", "sxh --resume ses_1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q lacks %q", got, want)
		}
	}
	apply("process.exited", map[string]any{"process_id": "prc_1", "exit_code": 0, "status": "exited"})
	if got := backgroundNote(s, "ses_1"); strings.Contains(got, "npm run dev") {
		t.Fatalf("exited process still named: %q", got)
	}
}
