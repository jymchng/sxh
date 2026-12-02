package daemonlink

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"

	"github.com/sxh-io/sxh/internal/tui/state"
)

func eph(typ string, payload map[string]any) state.Event {
	b, _ := json.Marshal(payload)
	return state.Event{Envelope: events.Envelope{Type: typ, Payload: b}}
}

func TestCoalesceMergesAdjacentDeltasOnly(t *testing.T) {
	var b batch
	b.appendEphemeral(eph("message.delta", map[string]any{"turn_id": "t1", "delta": "Hel"}))
	b.appendEphemeral(eph("message.delta", map[string]any{"turn_id": "t1", "delta": "lo"}))
	b.appendEphemeral(eph("message.delta", map[string]any{"turn_id": "t1", "delta": "x", "kind": "thinking"}))
	b.appendEphemeral(eph("tool.output", map[string]any{"call_id": "c1", "stream": "stdout", "chunk": "a\n"}))
	b.appendEphemeral(eph("tool.output", map[string]any{"call_id": "c1", "stream": "stdout", "chunk": "b\n"}))
	b.appendEphemeral(eph("message.delta", map[string]any{"turn_id": "t1", "delta": " world"}))
	if len(b.events) != 4 {
		t.Fatalf("got %d events, want 4 (text, thinking, output, text)", len(b.events))
	}
	var p struct{ Delta, Chunk, Kind string }
	_ = json.Unmarshal(b.events[0].Payload, &p)
	if p.Delta != "Hello" {
		t.Fatalf("merged delta %q", p.Delta)
	}
	_ = json.Unmarshal(b.events[2].Payload, &p)
	if p.Chunk != "a\nb\n" {
		t.Fatalf("merged chunk %q", p.Chunk)
	}
	_ = json.Unmarshal(b.events[3].Payload, &p)
	if p.Delta != " world" {
		t.Fatalf("order not preserved: %q", p.Delta)
	}
}

func TestDefaultBackoffSchedule(t *testing.T) {
	base := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second}
	for i, want := range base {
		for n := 0; n < 50; n++ {
			got := DefaultBackoff(i + 1)
			lo, hi := time.Duration(float64(want)*0.8), time.Duration(float64(want)*1.2)
			if got < lo || got > hi {
				t.Fatalf("attempt %d: %v outside [%v, %v]", i+1, got, lo, hi)
			}
		}
	}
}

func TestGatesFromFeaturesOrMethods(t *testing.T) {
	c := CapabilitiesFrom("1", []string{"session.configure"}, []string{"turn_queue"})
	if !c.Gate(GateTurnQueue) {
		t.Fatal("feature string should open the gate")
	}
	if !c.Gate(GateSessionConfigure) {
		t.Fatal("method presence should open the gate")
	}
	if c.Gate(GateGrantScopes) || c.Gate(GatePermissionModes) {
		t.Fatal("absent capability must keep the gate closed")
	}
	if GateTurnQueue.Requirement() != "turn_queue / turn.queue.list" {
		t.Fatalf("requirement %q", GateTurnQueue.Requirement())
	}
}

func TestDefaultSessionName(t *testing.T) {
	at := time.Date(2026, 12, 2, 9, 5, 0, 0, time.UTC)
	if got := DefaultSessionName("/home/x/src/calc/", at); got != "calc-1202-0905" {
		t.Fatalf("got %q", got)
	}
	if got := DefaultSessionName("/", at); got != "session-1202-0905" {
		t.Fatalf("got %q", got)
	}
}

func TestAlreadyDecidedMessage(t *testing.T) {
	err := &AlreadyDecidedError{Approval: state.Approval{State: state.ApprovalApproved, ResolvedBy: "laptop"}}
	if err.Error() != "Approved by laptop" {
		t.Fatalf("got %q", err.Error())
	}
}

func TestRegisterGateAliasesAndMethods(t *testing.T) {
	g := Gate("test_gate_x")
	RegisterGate(g, []string{"x.list"}, "x_feature")
	if CapabilitiesFrom("v", nil, nil).Gate(g) {
		t.Fatal("gate must be closed without capability")
	}
	if !CapabilitiesFrom("v", nil, []string{"x_feature"}).Gate(g) {
		t.Fatal("alias feature must open the gate")
	}
	if !CapabilitiesFrom("v", []string{"x.list"}, nil).Gate(g) {
		t.Fatal("registered method must open the gate")
	}
}
