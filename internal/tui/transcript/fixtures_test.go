package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// t0 is the fixed clock of every golden.
var t0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func TestMain(m *testing.M) {
	// Turn summaries print local wall-clock times; pin the zone.
	time.Local = time.UTC
	os.Exit(m.Run())
}

// fx builds a session the way daemonlink feeds it: a snapshot, then
// durable events with increasing sequence numbers (message.created carries
// the fetched Item) and ephemeral events with sequence 0.
type fx struct {
	t   testing.TB
	s   *state.Session
	m   *Model // synced after every event when set
	seq int64
	n   int
	at  time.Time
	// equiv, when set, checks after every event that the model's block
	// list equals a full rebuild (PERF-GUARD-08) with these caches.
	equiv *equivCaches
}

func newFx(t testing.TB) *fx {
	f := &fx{t: t, s: state.New(), at: t0.Add(-10 * time.Minute)}
	ch := f.s.Load(state.Snapshot{Session: state.SessionInfo{
		ID: "S1", Name: "calc", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE",
		Config: map[string]string{"provider": "anthropic", "model": "claude-sonnet-4-5"},
	}})
	f.sync(ch)
	return f
}

func (f *fx) withModel(m *Model) *fx { f.m = m; return f }

func (f *fx) sync(ch state.Change) {
	if f.m != nil {
		f.m.Sync(f.s, ch)
		if ch.Reset {
			f.equiv.reset()
		}
		if t, ok := f.t.(*testing.T); ok && (f.equiv != nil || f.n <= equivAlwaysItems) {
			t.Helper()
			checkEquiv(t, f.m, f.equiv, "an event")
		}
	}
}

// equivAlwaysItems: every fixture that syncs a model checks the block
// list against a full rebuild after each event while the session is
// small (PERF-GUARD-08); bigger sessions only when asked (f.equiv).
const equivAlwaysItems = 400

// tick advances the fixture clock.
func (f *fx) tick(d time.Duration) { f.at = f.at.Add(d) }

func (f *fx) apply(e state.Event) state.Change {
	f.t.Helper()
	if e.OccurredAt.IsZero() {
		e.OccurredAt = f.at
	}
	e.SessionID = "S1"
	e.Received = e.OccurredAt
	ch := f.s.Apply(e)
	if ch.Gap != nil || ch.Unhandled {
		f.t.Fatalf("event %s: gap=%v unhandled=%v", e.Type, ch.Gap, ch.Unhandled)
	}
	f.sync(ch)
	return ch
}

// durable applies a durable event.
func (f *fx) durable(typ string, payload any) state.Change {
	f.seq++
	return f.apply(state.Event{Envelope: events.Envelope{Type: typ, Sequence: f.seq, Payload: mustJSON(f.t, payload)}})
}

// live applies an ephemeral event.
func (f *fx) live(typ string, payload any) state.Change {
	return f.apply(state.Event{Envelope: events.Envelope{Type: typ, Payload: mustJSON(f.t, payload)}})
}

func mustJSON(t testing.TB, v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// startTurn starts a turn and adds its user message.
func (f *fx) startTurn(id, input string) {
	f.seq++
	at := f.at
	f.apply(state.Event{
		Envelope: events.Envelope{Type: "turn.started", Sequence: f.seq, Payload: mustJSON(f.t, map[string]any{"turn_id": id})},
		Turn:     &state.Turn{ID: id, SessionID: "S1", Input: input, Status: state.TurnRunning, StartedAt: &at, CreatedAt: at, UpdatedAt: at},
	})
	f.item(id, state.ItemUser, map[string]any{"text": input})
}

// item adds a durable item through message.created.
func (f *fx) item(turnID, typ string, content any) *state.Item {
	f.n++
	f.seq++
	it := &state.Item{
		ID: fmt.Sprintf("item-%03d", f.n), SessionID: "S1", TurnID: turnID, Type: typ,
		Content: mustJSON(f.t, content), Seq: int64(f.n), CreatedAt: f.at,
	}
	f.apply(state.Event{
		Envelope: events.Envelope{Type: "message.created", Sequence: f.seq, Payload: mustJSON(f.t, map[string]any{
			"item_id": it.ID, "turn_id": turnID, "type": typ,
		})},
		Item: it,
	})
	return f.s.Item(it.ID)
}

func (f *fx) user(turnID, text string) *state.Item {
	return f.item(turnID, state.ItemUser, map[string]any{"text": text})
}

func (f *fx) assistant(turnID, text string) *state.Item {
	return f.item(turnID, state.ItemAssistant, map[string]any{"text": text})
}

func (f *fx) reasoning(turnID, text string) *state.Item {
	return f.item(turnID, state.ItemReasoning, map[string]any{"summary": text})
}

func (f *fx) system(turnID, text string) *state.Item {
	return f.item(turnID, state.ItemSystem, map[string]any{"text": text})
}

func (f *fx) call(turnID, callID, name string, args map[string]any) *state.Item {
	return f.item(turnID, state.ItemToolCall, map[string]any{"call_id": callID, "name": name, "arguments": args})
}

// result adds a tool result in today's nested shape {output:{output,is_error}}.
func (f *fx) result(turnID, callID, output string, isErr bool) *state.Item {
	return f.item(turnID, state.ItemToolResult, map[string]any{
		"call_id": callID, "output": map[string]any{"output": output, "is_error": isErr},
	})
}

func (f *fx) toolStarted(turnID, callID, name string) {
	f.durable("tool.execution.started", map[string]any{"tool": name, "turn_id": turnID, "call_id": callID})
}

func (f *fx) toolEnded(turnID, callID, name string, failed bool) {
	typ := "tool.execution.completed"
	if failed {
		typ = "tool.execution.failed"
	}
	f.durable(typ, map[string]any{"tool": name, "turn_id": turnID, "call_id": callID, "duration_ms": 1200})
}

func (f *fx) toolOutput(callID, chunk string) {
	f.live("tool.output", map[string]any{"call_id": callID, "stream": "stdout", "chunk": chunk})
}

// runTool adds a call that ran and returned output.
func (f *fx) runTool(turnID, callID, name string, args map[string]any, output string, isErr bool) {
	f.call(turnID, callID, name, args)
	f.toolStarted(turnID, callID, name)
	f.tick(2 * time.Second)
	f.result(turnID, callID, output, isErr)
	f.toolEnded(turnID, callID, name, isErr)
}

func (f *fx) delta(turnID, text string) {
	f.live("message.delta", map[string]any{"turn_id": turnID, "delta": text})
}

func (f *fx) thinking(turnID, text string) {
	f.live("message.delta", map[string]any{"turn_id": turnID, "delta": text, "kind": "thinking"})
}

func (f *fx) permission(typ, approvalID, turnID, tool, callID, note string) {
	f.durable(typ, map[string]any{
		"approval_id": approvalID, "turn_id": turnID, "tool": tool, "call_id": callID,
		"operation": "execute", "resource": tool, "note": note, "resolution_note": note,
	})
}

func (f *fx) finish(turnID, status, errText string) {
	typ := map[string]string{
		state.TurnCompleted: "turn.completed", state.TurnFailed: "turn.failed",
		state.TurnCancelled: "turn.cancelled", state.TurnInterrupted: "turn.interrupted",
	}[status]
	f.durable(typ, map[string]any{"turn_id": turnID, "status": status, "error": errText})
}

// opts are the golden render options: dark theme, Unicode glyphs, full
// motion, fixed clock.
func opts() Options {
	return Options{Theme: theme.Default(), Glyphs: term.Unicode, Now: t0, Motion: anim.MotionFull, Hyperlinks: true}
}

var testHeader = Header{Version: "0.1.0", DaemonVersion: "0.1.0", Model: "claude-sonnet-4-5", Provider: "anthropic", Cwd: "~/src/calc"}
