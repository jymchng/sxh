package daemonlink

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// PERF-WIRE-11: an event that carries its record inline needs no
// request; one without it (an older daemon) still goes to enrich.
func TestInlineRecordTakesTheEventsRecord(t *testing.T) {
	item := state.Event{Envelope: events.Envelope{Type: "message.created", Sequence: 1,
		Payload:    json.RawMessage(`{"item_id":"i1"}`),
		InlineItem: json.RawMessage(`{"id":"i1","type":"assistant_message","content":{"text":"hi"},"seq":4,"tool_name":"x"}`)}}
	if !inlineRecord(&item) || item.Item == nil || item.Item.ID != "i1" || item.Item.Seq != 4 {
		t.Fatalf("message.created: %+v", item.Item)
	}
	turn := state.Event{Envelope: events.Envelope{Type: "turn.started", Sequence: 2, InlineTurn: json.RawMessage(`{"id":"t1","input":"go"}`)}}
	if !inlineRecord(&turn) || turn.Turn == nil || turn.Turn.Input != "go" {
		t.Fatalf("turn.started: %+v", turn.Turn)
	}
	apr := state.Event{Envelope: events.Envelope{Type: "permission.requested", Sequence: 3, InlineApproval: json.RawMessage(`{"id":"a1","tool":"Bash"}`)}}
	if !inlineRecord(&apr) || apr.Approval == nil || apr.Approval.Tool != "Bash" {
		t.Fatalf("permission.requested: %+v", apr.Approval)
	}
	for _, typ := range []string{"message.created", "message.updated", "turn.started", "turn.queued", "permission.requested"} {
		old := state.Event{Envelope: events.Envelope{Type: typ, Sequence: 1, Payload: json.RawMessage(`{"item_id":"i1"}`)}}
		if inlineRecord(&old) {
			t.Errorf("%s without a record does not fall back to enrich", typ)
		}
	}
	other := state.Event{Envelope: events.Envelope{Type: "turn.completed", Sequence: 1}}
	if !inlineRecord(&other) || other.Turn != nil {
		t.Errorf("turn.completed: enrich never fetched for it, and the record is not taken")
	}
}
