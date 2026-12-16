package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

func testDelta(i int, item, kind, text string) events.Envelope {
	p, _ := json.Marshal(map[string]any{"turn_id": "turn_1", "iteration": 1, "item_id": item, "kind": kind,
		"index": i, "attempt": 1, "delta": text})
	typ := "message.delta"
	if kind == "thinking" {
		typ = "agent.thinking"
	}
	return events.Envelope{ID: fmt.Sprintf("evt_%d", i), Type: typ, Version: 1, SessionID: "ses_1",
		OccurredAt: time.Unix(1700000000, 0).UTC(), Payload: p, Wire: events.NewWire()}
}

// PERF-WIRE-14: the event frame spliced around the envelope's cached
// JSON is, byte for byte, the frame jsonrpc.NewNotification built.
func TestEventFrameBytes(t *testing.T) {
	durable := events.Envelope{ID: "evt_d", Type: "message.created", Version: 1, SessionID: "ses_<1>&",
		Sequence: 42, OccurredAt: time.Unix(1700000000, 5).UTC(), Payload: json.RawMessage(`{ "item_id": "itm_1" }`),
		InlineItem: json.RawMessage(`{"id":"itm_1","content":{"text":"a <b> & é"}}`)}
	for _, env := range []events.Envelope{durable, testDelta(3, "itm_2", "text", "fox <jumps> & \"quotes\"\n é")} {
		for _, sub := range []uint64{0, 7, 1 << 40} {
			want, err := jsonrpc.NewNotification(methods.NotifyEvent, dto.EventFrame{
				SubscriptionID: sub, SessionID: env.SessionID, Kind: string(env.Kind()), Envelope: env})
			if err != nil {
				t.Fatal(err)
			}
			got, err := eventFrame(sub, env.SessionID, string(env.Kind()), env)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Fatalf("frame differs:\n got %s\nwant %s", got, want)
			}
		}
	}
}

// PERF-WIRE-14: a compact frame carries the stream's item, kind, index
// and text in the payload's own encoding; it is a quarter of the full
// frame's size.
func TestCompactFrame(t *testing.T) {
	env := testDelta(12, "item_01JABCDEFGHJKMNPQRSTVWXYZ", "text", " fox <&>")
	d, ok := env.DeltaOf()
	if !ok {
		t.Fatal("not a delta")
	}
	got := compactFrame(5, d)
	want := `{"jsonrpc":"2.0","method":"d","params":[5,"item_01JABCDEFGHJKMNPQRSTVWXYZ","text",12," fox ` + "\\u003c\\u0026\\u003e" + `"]}`
	if string(got) != want {
		t.Fatalf("compact frame\n got %s\nwant %s", got, want)
	}
	merged := d
	merged.RawText, merged.RawIndex, merged.Text = nil, nil, " fox <&> and more"
	if got := compactFrame(5, merged); !strings.Contains(string(got), `,12," fox \u003c\u0026\u003e and more"]}`) {
		t.Fatalf("merged compact frame %s", got)
	}
	full, _ := eventFrame(5, env.SessionID, "ephemeral", env)
	t.Logf("delta frame: %d B full, %d B compact", len(full), len(got))
	if len(got) > 120 {
		t.Errorf("compact frame of %d B, budget 120 (PRD-02)", len(got))
	}
}

// PERF-WIRE-13: a writer that does not take frames: the deltas of one
// stream merge into the queued one, nothing is lost, other ephemeral
// frames are dropped past the queue's capacity.
func TestOutboundMergesDeltas(t *testing.T) {
	o := newOutbound(8, 16, time.Second)
	var want strings.Builder
	push := func(i int, item, kind, text string) {
		env := testDelta(i, item, kind, text)
		d, _ := env.DeltaOf()
		raw, _ := eventFrame(1, env.SessionID, "ephemeral", env)
		o.pushDelta(raw, &frameMerge{sub: 1, session: env.SessionID, run: events.NewDeltaRun(env, d)}, d)
	}
	for i := 0; i < 3000; i++ {
		text := fmt.Sprintf("[%d]", i)
		push(i, "itm_a", "text", text)
		want.WriteString(text)
		if i%1000 == 999 {
			for k := 0; k < 40; k++ {
				o.push([]byte(`{"progress":1}`), events.KindEphemeral)
			}
		}
	}
	var got strings.Builder
	frames, progress, last := 0, 0, int64(-1)
	for o.pending() {
		b, ok := o.next()
		if !ok {
			break
		}
		frames++
		if string(b) == `{"progress":1}` {
			progress++
			continue
		}
		var f struct {
			Params struct {
				Envelope events.Envelope `json:"envelope"`
			} `json:"params"`
		}
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatal(err)
		}
		d, ok := events.ParseDelta(f.Params.Envelope)
		if !ok {
			t.Fatalf("frame %s", b)
		}
		if d.Index <= last {
			t.Fatalf("index %d after %d", d.Index, last)
		}
		last = d.Index
		got.WriteString(d.Text)
	}
	if got.String() != want.String() {
		t.Fatalf("text lost: %d of %d bytes", got.Len(), want.Len())
	}
	if frames > 20 {
		t.Errorf("%d frames for 3,000 deltas and 120 progress frames", frames)
	}
	if o.dropped.Load() != int64(120-progress) {
		t.Errorf("dropped %d, progress frames delivered %d", o.dropped.Load(), progress)
	}
	t.Logf("3,000 deltas + 120 progress: %d frames (%d merged, %d dropped)", frames, o.merged.Load(), o.dropped.Load())
}

// BenchmarkDeltaFrame is the daemon's cost per streamed delta for four
// viewers: the frame each connection used to encode (legacy), the event
// frame encoded once and spliced (full), and the compact frame
// (PERF-WIRE-14). Bytes per frame are reported as B/frame.
func BenchmarkDeltaFrame(b *testing.B) {
	const viewers = 4
	for _, mode := range []string{"setup", "legacy", "full", "compact"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			size := 0
			for i := 0; i < b.N; i++ {
				env := testDelta(i, "item_01JABCDEFGHJKMNPQRSTVWXYZ", "text", " fox")
				env.SessionID = "ses_0123456789abcdef0123456789abcdef"
				for v := 0; v < viewers && mode != "setup"; v++ {
					var raw []byte
					switch mode {
					case "legacy":
						raw, _ = jsonrpc.NewNotification(methods.NotifyEvent, dto.EventFrame{
							SubscriptionID: uint64(v + 1), SessionID: env.SessionID, Kind: "ephemeral", Envelope: env})
					case "full":
						raw, _ = eventFrame(uint64(v+1), env.SessionID, "ephemeral", env)
					case "compact":
						d, _ := env.DeltaOf()
						raw = compactFrame(uint64(v+1), d)
					}
					size = len(raw)
				}
			}
			b.ReportMetric(float64(size), "B/frame")
		})
	}
}
