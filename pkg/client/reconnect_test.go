package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// nextEnv reads the next envelope or fails.
func nextEnv(t *testing.T, s *SessionStream) Envelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	env, ok := s.Next(ctx)
	if !ok {
		t.Fatalf("stream ended (err=%v)", s.Err())
	}
	return env
}

// expectSeq reads the next envelope and checks it is durable seq.
func expectSeq(t *testing.T, s *SessionStream, seq int64) {
	t.Helper()
	if env := nextEnv(t, s); env.Sequence != seq {
		t.Fatalf("got %s seq %d, want seq %d", env.Type, env.Sequence, seq)
	}
}

func expectClient(t *testing.T, s *SessionStream, typ string) ClientEvent {
	t.Helper()
	env := nextEnv(t, s)
	if env.Type != typ || env.Sequence != 0 {
		t.Fatalf("got %s seq %d, want %s", env.Type, env.Sequence, typ)
	}
	v, err := DecodeEvent(env)
	if err != nil {
		t.Fatal(err)
	}
	return *v.(*ClientEvent)
}

func TestSessionStreamFillsSequenceGapFromReplay(t *testing.T) {
	w := newFakeWire()
	w.handle("events.replay", replayStore(10))
	c := New(w, Options{})
	t.Cleanup(func() { _ = c.Close() })
	s := &SessionStream{C: make(chan Envelope, 32), session: "ses", client: c, done: make(chan struct{})}

	for _, seq := range []int64{1, 1, 5} {
		if _, ok := s.handle(envAt(seq)); !ok {
			t.Fatalf("handle %d stopped", seq)
		}
	}
	expectSeq(t, s, 1) // the duplicate 1 is dropped
	for seq := int64(2); seq <= 4; seq++ {
		expectSeq(t, s, seq)
	}
	bf := expectClient(t, s, EventClientBackfilled)
	if bf.From != 1 || bf.To != 4 || bf.Count != 3 {
		t.Fatalf("backfilled = %+v", bf)
	}
	expectSeq(t, s, 5)
	if s.Cursor() != 5 {
		t.Fatalf("cursor = %d", s.Cursor())
	}

	// A gap the store cannot fill asks for a resubscribe.
	if r, ok := s.handle(envAt(20)); ok || r != fwdResub {
		t.Fatalf("unfillable gap: r=%v ok=%v", r, ok)
	}
}

// dialer hands out scripted fake wires in order.
type dialer struct {
	mu    sync.Mutex
	wires []*fakeWire
	n     int
	opts  Options
}

func (d *dialer) dial(ctx context.Context) (*Client, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.n >= len(d.wires) {
		return nil, errors.New("connection refused")
	}
	w := d.wires[d.n]
	d.n++
	return New(w, d.opts), nil
}

func attachOK(json.RawMessage) (any, *jsonrpc.Error) {
	return map[string]any{"id": "att", "session_id": "ses", "client_id": "fixed", "role": "controller"}, nil
}

func TestSessionStreamReconnectsResubscribesAndBackfills(t *testing.T) {
	w1, w2 := newFakeWire(), newFakeWire()
	w1.handle("session.attach", attachOK)
	w1.handle("events.subscribe", subscribeAs(1))
	w2.handle("session.attach", attachOK)
	w2.handle("events.latest", func(json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"sequence": 4, "exists": true}, nil
	})
	var resubCursor int64 = -1
	w2.handle("events.subscribe", func(p json.RawMessage) (any, *jsonrpc.Error) {
		var q struct {
			Cursor int64 `json:"cursor"`
		}
		_ = json.Unmarshal(p, &q)
		resubCursor = q.Cursor
		go func() {
			time.Sleep(20 * time.Millisecond)
			w2.durable(2, 2) // already delivered: dropped
			w2.durable(2, 3)
			w2.durable(2, 4)
			w2.durable(2, 5)
		}()
		return map[string]any{"subscription_id": 2, "cursor": q.Cursor}, nil
	})
	d := &dialer{wires: []*fakeWire{w1, w2}, opts: Options{ClientID: "fixed"}}
	s, err := OpenSessionStream(context.Background(), nil, SessionStreamOptions{
		SessionID: "ses", Role: "controller", Reconnect: true, Dial: d.dial,
		Backoff: Backoff{Initial: time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	w1.durable(1, 1)
	w1.durable(1, 2)
	expectSeq(t, s, 1)
	expectSeq(t, s, 2)
	w1.kill()

	dis := expectClient(t, s, EventClientDisconnected)
	if dis.Cursor != 2 || dis.Reason == "" {
		t.Fatalf("disconnected = %+v", dis)
	}
	rec := expectClient(t, s, EventClientReconnected)
	if rec.Cursor != 2 || rec.Attempts != 1 {
		t.Fatalf("reconnected = %+v", rec)
	}
	expectSeq(t, s, 3)
	expectSeq(t, s, 4)
	bf := expectClient(t, s, EventClientBackfilled)
	if bf.From != 2 || bf.To != 4 || bf.Count != 2 {
		t.Fatalf("backfilled = %+v", bf)
	}
	expectSeq(t, s, 5)
	if resubCursor != 2 || s.Reconnects() != 1 {
		t.Fatalf("resubscribed from %d, reconnects %d", resubCursor, s.Reconnects())
	}
	// Re-attached with the same client id and role.
	att := w2.callsOf("session.attach")
	if len(att) != 1 {
		t.Fatalf("attach calls = %d", len(att))
	}
	var a struct {
		ClientID string `json:"client_id"`
		Role     string `json:"role"`
	}
	_ = json.Unmarshal(att[0], &a)
	if a.ClientID != "fixed" || a.Role != "controller" {
		t.Fatalf("re-attach = %+v", a)
	}
	// Calls go to the live connection.
	w2.handle("runtime.health", func(json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"status": "ok"}, nil
	})
	var h Health
	if err := s.Do(context.Background(), "runtime.health", map[string]any{}, &h); err != nil || h.Status != "ok" {
		t.Fatalf("Do = %v %+v", err, h)
	}
}

func TestSessionStreamWithoutReconnectEndsWithConnection(t *testing.T) {
	w := newFakeWire()
	w.handle("events.subscribe", subscribeAs(1))
	c := New(w, Options{})
	s, err := OpenSessionStream(context.Background(), c, SessionStreamOptions{SessionID: "ses"})
	if err != nil {
		t.Fatal(err)
	}
	w.durable(1, 1)
	expectSeq(t, s, 1)
	w.kill()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not end")
	}
	if !errors.Is(s.Err(), ErrConnectionLost) {
		t.Fatalf("err = %v", s.Err())
	}
	if _, err := OpenSessionStream(context.Background(), nil, SessionStreamOptions{SessionID: "ses", Reconnect: true}); !errors.Is(err, ErrNoDialer) {
		t.Fatalf("reconnect without dialer: %v", err)
	}
}

func TestSessionStreamStopsOnPermanentReconnectError(t *testing.T) {
	w1, w2 := newFakeWire(), newFakeWire()
	w1.handle("events.subscribe", subscribeAs(1))
	w2.handle("events.latest", func(json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"sequence": 0, "exists": false}, nil
	})
	w2.handle("session.attach", func(json.RawMessage) (any, *jsonrpc.Error) {
		return nil, jsonrpc.NotFound("session ses")
	})
	w1.handle("session.attach", attachOK)
	d := &dialer{wires: []*fakeWire{w1, w2}}
	s, err := OpenSessionStream(context.Background(), nil, SessionStreamOptions{
		SessionID: "ses", Role: "controller", Reconnect: true, Dial: d.dial, Backoff: Backoff{Initial: time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	w1.kill()
	expectClient(t, s, EventClientDisconnected)
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not end")
	}
	if !IsNotFound(s.Err()) {
		t.Fatalf("err = %v", s.Err())
	}
}

func TestSessionStreamGivesUpAfterMaxAttempts(t *testing.T) {
	w1 := newFakeWire()
	w1.handle("events.subscribe", subscribeAs(1))
	d := &dialer{wires: []*fakeWire{w1}}
	s, err := OpenSessionStream(context.Background(), nil, SessionStreamOptions{
		SessionID: "ses", Reconnect: true, Dial: d.dial, Backoff: Backoff{Initial: time.Millisecond, MaxAttempts: 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	w1.kill()
	expectClient(t, s, EventClientDisconnected)
	<-s.Done()
	if s.Err() == nil || d.n != 1 {
		t.Fatalf("err = %v, dials = %d", s.Err(), d.n)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := s.Connected(ctx); err == nil {
		t.Fatal("Connected after give-up must fail")
	}
}

func TestBackoffDelay(t *testing.T) {
	b := Backoff{Initial: 10 * time.Millisecond, Max: 50 * time.Millisecond}
	for n, want := range map[int]time.Duration{1: 10, 2: 20, 3: 40, 4: 50, 9: 50} {
		if got := b.Delay(n); got != want*time.Millisecond {
			t.Fatalf("delay(%d) = %v, want %v", n, got, want*time.Millisecond)
		}
	}
	if (Backoff{}).Delay(1) != 100*time.Millisecond {
		t.Fatal("default initial")
	}
}

func TestDecodeEventTypes(t *testing.T) {
	cases := map[string]any{
		EventTurnCompleted:     &TurnEvent{},
		EventMessageDelta:      &DeltaEvent{},
		EventUsageRecorded:     &UsageRecordedEvent{},
		EventModelFallback:     &ModelFallbackEvent{},
		EventPermissionDenied:  &PermissionEvent{},
		EventClientReconnected: &ClientEvent{},
	}
	for typ, want := range cases {
		v, err := DecodeEvent(Envelope{Type: typ, Payload: json.RawMessage(`{}`)})
		if err != nil {
			t.Fatal(err)
		}
		if got, w := typeName(v), typeName(want); got != w {
			t.Fatalf("%s decoded as %s, want %s", typ, got, w)
		}
	}
	v, err := DecodeEvent(Envelope{Type: "area.custom", Payload: json.RawMessage(`{"x":1}`)})
	if raw, ok := v.(json.RawMessage); err != nil || !ok || string(raw) != `{"x":1}` {
		t.Fatalf("unknown type = %T %v", v, err)
	}
	if _, err := DecodeEvent(Envelope{Type: EventTurnStarted, Payload: json.RawMessage(`[1]`)}); err == nil {
		t.Fatal("bad payload must fail")
	}
	var u UsageRecordedEvent
	cost := `{"model":"m","priced":true,"cost_micro_usd":1500000,"session_totals":{"requests":2,"cost_micro_usd":3000000,"priced":true}}`
	if err := DecodePayload(Envelope{Type: EventUsageRecorded, Payload: json.RawMessage(cost)}, &u); err != nil {
		t.Fatal(err)
	}
	if usd, ok := u.SessionTotals.CostUSD(); !ok || usd != 3 || *u.CostMicroUSD != 1500000 {
		t.Fatalf("usage = %+v", u)
	}
	if _, ok := (UsageTotals{}).CostUSD(); ok {
		t.Fatal("unpriced totals have no cost")
	}
}

func typeName(v any) string { return fmt.Sprintf("%T", v) }

func TestRequestTimeoutBoundsCalls(t *testing.T) {
	w := newFakeWire()
	w.handle("slow", func(json.RawMessage) (any, *jsonrpc.Error) { return noReply, nil })
	w.handle("late", func(json.RawMessage) (any, *jsonrpc.Error) {
		time.Sleep(100 * time.Millisecond)
		return map[string]any{"ok": true}, nil
	})
	c := New(w, Options{RequestTimeout: 20 * time.Millisecond})
	t.Cleanup(func() { _ = c.Close() })

	start := time.Now()
	if err := c.Do(context.Background(), "slow", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("timeout not applied")
	}
	// An explicit context deadline wins over the default.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out struct{ OK bool }
	if err := c.Do(ctx, "late", nil, &out); err != nil || !out.OK {
		t.Fatalf("explicit deadline: %v %+v", err, out)
	}
	// A context that is already done sends nothing.
	n := len(w.callsOf("slow"))
	done, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if err := c.Do(done, "slow", nil, nil); !errors.Is(err, context.Canceled) || len(w.callsOf("slow")) != n {
		t.Fatalf("cancelled ctx: %v, calls %d -> %d", err, n, len(w.callsOf("slow")))
	}
}
