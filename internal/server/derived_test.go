package server_test

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// PERF-WIRE-15: a subscription that accepts context.changed receives the
// session's context level after a model call, and the pushed value is
// what session.context answers then (every pushed member equals the
// member of the same name in session.context's answer).
//
// PERF-WIRE-17: a turn that changes no settings and no extension emits
// neither settings.changed nor extensions.reloaded, and each
// session.updated it emits changes the session.
func TestContextChangedPushEqualsSessionContext(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	caps, err := e.c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(caps.Features, client.FeatureContextChangedEvent) {
		t.Fatalf("runtime.capabilities does not advertise %s", client.FeatureContextChangedEvent)
	}
	cw := e.d.Client(t, client.Options{ContextEvents: true})
	if _, err := cw.SessionAttach(ctx, e.sid, "observer"); err != nil {
		t.Fatal(err)
	}
	latest, _, err := cw.EventsLatest(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	st, err := cw.Subscribe(ctx, e.sid, latest, 4096)
	if err != nil {
		t.Fatal(err)
	}
	before, err := cw.SessionGet(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}

	e.d.Fake().SetSteps(fake.ScriptStep{Text: []string{"The ", "answer."}, Usage: &fake.UsageSpec{Input: 1200, Output: 8}})
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "what is the answer", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Read the stream until the turn completed and the level came.
	var got []events.Envelope
	var pushed *events.Envelope
	completed := false
	deadline := time.After(20 * time.Second)
	for !completed || pushed == nil {
		select {
		case ev := <-st.C:
			got = append(got, ev)
			switch ev.Type {
			case client.EventContextChanged:
				if pushed != nil {
					t.Fatalf("two context.changed for one model call: %s then %s", pushed.Payload, ev.Payload)
				}
				pushed = &got[len(got)-1]
			case "turn.completed":
				completed = true
			}
		case <-deadline:
			t.Fatalf("no context.changed after the turn (completed %v); events: %v", completed, types(got))
		}
	}
	e.waitTurn(tr.ID, "COMPLETED")

	// The pushed level is what session.context answers.
	var raw json.RawMessage
	if err := cw.Do(ctx, "session.context", map[string]any{"session_id": e.sid}, &raw); err != nil {
		t.Fatal(err)
	}
	var answer map[string]json.RawMessage
	if err := json.Unmarshal(raw, &answer); err != nil {
		t.Fatal(err)
	}
	t.Logf("session.context answer %d B, context.changed payload %d B", len(raw), len(pushed.Payload))
	var push map[string]json.RawMessage
	if err := json.Unmarshal(pushed.Payload, &push); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"level", "percent_left", "context_tokens", "effective_window", "auto_compact", "enforced"} {
		if _, ok := push[k]; !ok {
			t.Errorf("context.changed lacks %s: %s", k, pushed.Payload)
		}
	}
	for k, v := range push {
		if string(answer[k]) != string(v) {
			t.Errorf("context.changed %s = %s, session.context answers %s", k, v, answer[k])
		}
	}
	var lvl client.ContextLevel
	if err := json.Unmarshal(pushed.Payload, &lvl); err != nil || lvl.SessionID != e.sid || lvl.ContextTokens <= 0 {
		t.Errorf("context.changed payload %s: %+v %v", pushed.Payload, lvl, err)
	}

	// PERF-WIRE-17: no spurious change events.
	prev := map[string]any{"status": string(before.Status), "name": before.Name, "metadata": before.Metadata}
	for _, ev := range got {
		switch ev.Type {
		case "settings.changed", "extensions.reloaded":
			t.Errorf("a turn that changed no settings or extension emitted %s: %s", ev.Type, ev.Payload)
		case "session.updated":
			var p map[string]any
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				t.Fatal(err)
			}
			next := map[string]any{"status": p["status"], "name": p["name"], "metadata": prev["metadata"]}
			if md, ok := p["metadata"].(map[string]any); ok {
				next["metadata"] = mergeMeta(prev["metadata"], md)
			}
			if reflect.DeepEqual(fmtJSON(next), fmtJSON(prev)) {
				t.Errorf("session.updated changes nothing: %s", ev.Payload)
			}
			prev = next
		}
	}
	t.Logf("events of the turn: %v", types(got))
}

func types(evs []events.Envelope) map[string]int {
	out := map[string]int{}
	for _, ev := range evs {
		out[ev.Type]++
	}
	return out
}

func mergeMeta(prev any, md map[string]any) map[string]any {
	out := map[string]any{}
	if p, ok := prev.(map[string]any); ok {
		for k, v := range p {
			out[k] = v
		}
	} else if p, ok := prev.(map[string]string); ok {
		for k, v := range p {
			out[k] = v
		}
	}
	for k, v := range md {
		out[k] = v
	}
	return out
}

func fmtJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
