package daemonlink

import (
	"encoding/json"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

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

// legacyMergeField is the coalescing merge before PERF-WIRE-03 (maps),
// kept as the reference the typed merge must match.
func legacyMergeField(a, b json.RawMessage, field string) json.RawMessage {
	var ma, mb map[string]any
	if json.Unmarshal(a, &ma) != nil || json.Unmarshal(b, &mb) != nil {
		return nil
	}
	sa, _ := ma[field].(string)
	sb, _ := mb[field].(string)
	if field == "delta" {
		ta, _ := ma["text"].(string)
		tb, _ := mb["text"].(string)
		if ta != "" || tb != "" {
			ma["text"] = ta + tb
		}
	}
	ma[field] = sa + sb
	out, _ := json.Marshal(ma)
	return out
}

// PERF-WIRE-03: the typed merge gives the same payloads (as decoded) as
// the map merge, for every kind of delta, alias and payload shape.
func TestCoalesceMatchesLegacyMerge(t *testing.T) {
	payloads := []struct {
		typ, field string
		p          []map[string]any
	}{
		{"message.delta", "delta", []map[string]any{
			{"turn_id": "t", "item_id": "i", "kind": "text", "index": 0, "attempt": 1, "iteration": 2, "delta": "He"},
			{"turn_id": "t", "item_id": "i", "kind": "text", "index": 1, "attempt": 1, "iteration": 2, "delta": "llo \"q\" \\ <b>&"},
			{"turn_id": "t", "item_id": "i", "kind": "text", "index": 2, "attempt": 1, "iteration": 2, "delta": " wörld\n"},
		}},
		{"message.delta", "delta", []map[string]any{ // older daemons: the text alias
			{"turn_id": "t", "delta": "a", "text": "a", "meta": map[string]any{"x": []any{1, "}", map[string]any{"y": "]"}}}},
			{"turn_id": "t", "delta": "b", "text": "b"},
		}},
		{"message.delta", "delta", []map[string]any{ // alias only on a later delta
			{"turn_id": "t", "delta": "a"},
			{"turn_id": "t", "delta": "b", "text": "b"},
			{"turn_id": "t", "delta": "c"},
		}},
		{"agent.thinking", "delta", []map[string]any{
			{"turn_id": "t", "delta": "x"}, {"turn_id": "t", "delta": "y"},
		}},
		{"tool.output", "chunk", []map[string]any{
			{"call_id": "c", "stream": "stdout", "tool": "Bash", "chunk": "a\n", "seq": 1},
			{"call_id": "c", "stream": "stdout", "tool": "Bash", "chunk": "b\n", "seq": 2},
		}},
		{"process.output", "chunk", []map[string]any{
			{"call_id": "p", "stream": "stderr", "chunk": "e1"}, {"call_id": "p", "stream": "stderr", "chunk": "e2"},
		}},
	}
	for _, tc := range payloads {
		var b batch
		var want json.RawMessage
		for i, p := range tc.p {
			ev := eph(tc.typ, p)
			b.appendEphemeral(ev)
			if i == 0 {
				want = ev.Payload
			} else {
				want = legacyMergeField(want, ev.Payload, tc.field)
			}
		}
		b.seal()
		if len(b.events) != 1 {
			t.Fatalf("%s: %d events, want 1", tc.typ, len(b.events))
		}
		var got, exp map[string]any
		if err := json.Unmarshal(b.events[0].Payload, &got); err != nil {
			t.Fatalf("%s: merged payload %s: %v", tc.typ, b.events[0].Payload, err)
		}
		_ = json.Unmarshal(want, &exp)
		gb, _ := json.Marshal(got)
		eb, _ := json.Marshal(exp)
		if string(gb) != string(eb) {
			t.Errorf("%s: merged %s, legacy %s", tc.typ, gb, eb)
		}
	}
}

// A batch flushes its merge; durable events end a merge.
func TestCoalesceSealsOnDurableAndFlush(t *testing.T) {
	var b batch
	b.appendEphemeral(eph("message.delta", map[string]any{"turn_id": "t", "delta": "a"}))
	b.appendEphemeral(eph("message.delta", map[string]any{"turn_id": "t", "delta": "b"}))
	b.appendDurable(state.Event{Envelope: events.Envelope{Type: "message.created", Sequence: 3, Payload: json.RawMessage(`{}`)}})
	b.appendEphemeral(eph("message.delta", map[string]any{"turn_id": "t", "delta": "c"}))
	b.appendEphemeral(eph("message.delta", map[string]any{"turn_id": "t", "delta": "d"}))
	var sent []state.Event
	b.flush(SenderFunc(func(m tea.Msg) { sent = append(sent, m.(EventsMsg).Events...) }), "s", false)
	if len(sent) != 3 {
		t.Fatalf("%d events, want 3", len(sent))
	}
	for i, want := range map[int]string{0: "ab", 2: "cd"} {
		var p struct{ Delta string }
		_ = json.Unmarshal(sent[i].Payload, &p)
		if p.Delta != want {
			t.Errorf("event %d delta %q, want %q", i, p.Delta, want)
		}
	}
}

func TestSetStringMembers(t *testing.T) {
	a := "T"
	for in, want := range map[string]string{
		`{}`:                                 `{"delta":"v"}`,
		` { "delta" : "x" , "n" : -1.5e3 } `: `{"n" : -1.5e3,"delta":"v"}`,
		`{"a":{"delta":"in"},"delta":"x","b":[]}`: `{"a":{"delta":"in"},"b":[],"delta":"v"}`,
		`{"s":"q\"}\\","delta":null,"t":true}`:    `{"s":"q\"}\\","t":true,"delta":"v"}`,
		`{"delta":"x","z":0}`:                     `{"z":0,"delta":"v"}`,
	} {
		if got := string(setStringMembers([]byte(in), "delta", "v", nil)); got != want {
			t.Errorf("setStringMembers(%s) = %s, want %s", in, got, want)
		}
	}
	if got := string(setStringMembers([]byte(`{"text":"x","delta":"y","k":1}`), "delta", "v", &a)); got != `{"k":1,"delta":"v","text":"T"}` {
		t.Errorf("alias: %s", got)
	}
}
