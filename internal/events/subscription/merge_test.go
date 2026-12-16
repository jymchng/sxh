package subscription

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/events"
)

func deltaEnv(typ, item, kind string, i int, text string) events.Envelope {
	p, _ := json.Marshal(map[string]any{"turn_id": "t1", "iteration": 1, "item_id": item, "kind": kind,
		"index": i, "attempt": 1, "delta": text})
	return events.Envelope{ID: fmt.Sprintf("e%d", i), Type: typ, SessionID: "s", Payload: p}
}

// PERF-WIRE-13: an ephemeral subscriber that does not read while a
// stream floods it loses nothing: past its buffer the deltas of one
// stream merge, in order, and other events keep their place.
func TestEphemeralOverflowMergesDeltas(t *testing.T) {
	b := NewBus()
	sub := b.Subscribe("s", Ephemeral, 16)
	defer sub.Unsubscribe()
	var want strings.Builder
	for i := 0; i < 5000; i++ {
		text := fmt.Sprintf("<%d>", i)
		typ, kind := "message.delta", "text"
		if i >= 2000 && i < 2100 {
			typ, kind = "agent.thinking", "thinking"
		}
		b.Publish("s", Ephemeral, deltaEnv(typ, "item", kind, i, text))
		if kind == "text" {
			want.WriteString(text)
		}
		if i == 3000 {
			b.Publish("s", Ephemeral, events.Envelope{Type: "usage.estimated", SessionID: "s", Payload: json.RawMessage(`{}`)})
		}
	}
	if sub.Dropped() != 0 {
		t.Fatalf("%d events dropped", sub.Dropped())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got strings.Builder
	frames, last, usageAt := 0, int64(-1), -1
	for sub.ovLen.Load() > 0 || len(sub.ch) > 0 {
		env, ok := sub.Next(ctx)
		if !ok {
			t.Fatal("subscription ended")
		}
		frames++
		if env.Type == "usage.estimated" {
			usageAt = got.Len()
			continue
		}
		d, ok := events.ParseDelta(env)
		if !ok {
			t.Fatalf("not a delta: %s", env.Payload)
		}
		if d.Index <= last {
			t.Fatalf("index %d after %d", d.Index, last)
		}
		last = d.Index
		if env.Type == "message.delta" {
			got.WriteString(d.Text)
		}
	}
	if got.String() != want.String() {
		t.Fatalf("text differs: %d of %d bytes", got.Len(), want.Len())
	}
	if usageAt != strings.Index(want.String(), "<3001>") {
		t.Errorf("usage.estimated moved: at %d", usageAt)
	}
	if frames > 16+8 {
		t.Errorf("%d events read, want the buffer plus a few merged ones", frames)
	}
	t.Logf("5,101 events published, %d read, %d merged", frames, sub.Merged())
}
