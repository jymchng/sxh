package state

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
)

// base is the fixed epoch of every test event; event N occurs at base+Ns.
var base = time.Date(2026, 5, 6, 7, 8, 0, 0, time.UTC)

func at(sec int64) time.Time { return base.Add(time.Duration(sec) * time.Second) }

type obj = map[string]any

func mustJSON(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// durable builds a durable event at sequence seq (occurred at base+seq s).
func durable(seq int64, typ string, payload any) Event {
	return Event{Envelope: events.Envelope{
		ID: fmt.Sprintf("evt_%03d", seq), Type: typ, Version: 1, SessionID: "ses_1",
		Sequence: seq, OccurredAt: at(seq), Payload: mustJSON(payload),
	}}
}

// ephemeral builds a live event (sequence 0) received at base+sec s.
func ephemeral(sec int64, typ string, payload any) Event {
	return Event{
		Envelope: events.Envelope{ID: fmt.Sprintf("eph_%d_%s", sec, typ), Type: typ, SessionID: "ses_1", Payload: mustJSON(payload)},
		Received: at(sec),
	}
}

func withItem(e Event, it Item) Event { e.Item = &it; return e }

func item(id, turn, typ string, seq int64, content any) Item {
	return Item{ID: id, SessionID: "ses_1", TurnID: turn, Type: typ, Content: mustJSON(content), Seq: seq, CreatedAt: at(seq)}
}

func userItem(id, turn string, seq int64, text string) Item {
	return item(id, turn, ItemUser, seq, obj{"text": text})
}

func assistantItem(id, turn string, seq int64, text string) Item {
	return item(id, turn, ItemAssistant, seq, obj{"text": text})
}

func callItem(id, turn string, seq int64, callID, name string) Item {
	return item(id, turn, ItemToolCall, seq, obj{"call_id": callID, "name": name, "arguments": obj{"command": "ls"}})
}

func resultItem(id, turn string, seq int64, callID string, output any) Item {
	return item(id, turn, ItemToolResult, seq, obj{"call_id": callID, "output": output})
}

func baseSnapshot(cursor int64) Snapshot {
	return Snapshot{
		Session: SessionInfo{ID: "ses_1", Name: "demo", WorkspacePath: "/w", Status: "ACTIVE",
			Config: map[string]string{"provider": "anthropic", "model": "m-1"}, CreatedAt: base},
		Cursor: cursor,
	}
}

// loaded returns a session loaded from an empty snapshot at cursor.
func loaded(t *testing.T, cursor int64) *Session {
	t.Helper()
	s := New()
	s.Load(baseSnapshot(cursor))
	return s
}

func applyAll(t *testing.T, s *Session, evs ...Event) Change {
	t.Helper()
	var ch Change
	for _, e := range evs {
		ch = ch.Merge(s.Apply(e))
	}
	return ch
}

func tp(p *time.Time) string {
	if p == nil {
		return "nil"
	}
	return p.UTC().Format(time.RFC3339Nano)
}

// dump renders the whole mirror (minus render revisions) deterministically,
// so two sessions can be compared for identical state.
func dump(s *Session) string {
	var b strings.Builder
	info := s.Info()
	fmt.Fprintf(&b, "cursor=%d loaded=%v info=%+v provider=%q model=%q usage=%+v pendingGap=%v\n",
		s.Cursor(), s.Loaded(), info, s.Provider(), s.Model(), s.Usage(), s.PendingGap())
	for _, it := range s.Items() {
		fmt.Fprintf(&b, "item %s turn=%s type=%s seq=%d missing=%v at=%s content=%s\n",
			it.ID, it.TurnID, it.Type, it.Seq, it.Missing, it.CreatedAt.Format(time.RFC3339), it.Content)
	}
	for _, t := range s.Turns() {
		fmt.Fprintf(&b, "turn %s status=%s input=%q result=%q err=%q q=%d reason=%q prov=%q model=%q usage=%+v started=%s completed=%s\n",
			t.ID, t.Status, t.Input, t.Result, t.Error, t.QueuePos, t.StatusReason, t.Provider, t.Model, t.Usage,
			tp(t.StartedAt), tp(t.CompletedAt))
	}
	for _, id := range s.apprOrder {
		a := *s.approvals[id]
		resolved := tp(a.ResolvedAt)
		a.ResolvedAt = nil
		fmt.Fprintf(&b, "approval %+v resolved=%s\n", a, resolved)
	}
	for _, k := range sortedKeys(s.tools) {
		fmt.Fprintf(&b, "tool %+v\n", *s.tools[k])
	}
	for _, k := range sortedKeys(s.streams) {
		st := *s.streams[k]
		st.Rev = 0
		fmt.Fprintf(&b, "stream %+v\n", st)
	}
	for _, w := range s.Workers() {
		fmt.Fprintf(&b, "worker %+v\n", *w)
	}
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func itemIDs(s *Session) []string {
	var out []string
	for _, it := range s.Items() {
		out = append(out, it.ID)
	}
	return out
}
