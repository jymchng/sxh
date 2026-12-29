package main

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// The lines of a compaction follow the tool result they came after: the
// live event names its call (OWN-122; ci-like run of the parity test on
// two cores: autocompact/raised and blocked wrote the status line before
// the result).
func TestFollowsCall(t *testing.T) {
	ev := func(typ string, seq int64, payload string) state.Event {
		return state.Event{Type: typ, Sequence: seq, Payload: []byte(payload)}
	}
	for _, c := range []struct {
		e    state.Event
		want string
	}{
		{ev("session.compacting", 0, `{"turn_id":"t1","phase":"started","after_call_id":"c9"}`), "c9"},
		{ev("session.context_window_raised", 0, `{"turn_id":"t1","after_call_id":"c9"}`), "c9"},
		{ev("session.compacting", 0, `{"turn_id":"t2","after_call_id":"c9"}`), ""},
		{ev("session.compacting", 0, `{"turn_id":"t1","phase":"started"}`), ""},
		{ev("tool.started", 0, `{"turn_id":"t1","after_call_id":"c9"}`), ""},
	} {
		if got := followsCall(c.e, "t1"); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.e.Type, c.e.Payload, got, c.want)
		}
	}
}
