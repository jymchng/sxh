package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// noReply makes a fakeWire handler swallow the request (no response).
var noReply = &struct{ x int }{}

type fakeCall struct {
	Method string
	Params json.RawMessage
}

// fakeWire is a scriptable in-memory daemon: handlers answer requests,
// tests inject notifications, kill simulates a lost connection.
type fakeWire struct {
	mu       sync.Mutex
	handlers map[string]func(json.RawMessage) (any, *jsonrpc.Error)
	calls    []fakeCall
	inbox    chan []byte
	dead     chan struct{}
	deadOnce sync.Once
}

func newFakeWire() *fakeWire {
	return &fakeWire{
		handlers: map[string]func(json.RawMessage) (any, *jsonrpc.Error){},
		inbox:    make(chan []byte, 1<<16),
		dead:     make(chan struct{}),
	}
}

func (w *fakeWire) handle(method string, h func(json.RawMessage) (any, *jsonrpc.Error)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.handlers[method] = h
}

func (w *fakeWire) send(data []byte) error {
	select {
	case <-w.dead:
		return errors.New("broken pipe")
	default:
	}
	var req struct {
		ID     *json.RawMessage `json:"id"`
		Method string           `json:"method"`
		Params json.RawMessage  `json:"params"`
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return err
	}
	w.mu.Lock()
	w.calls = append(w.calls, fakeCall{Method: req.Method, Params: req.Params})
	h := w.handlers[req.Method]
	w.mu.Unlock()
	if req.ID == nil {
		return nil
	}
	var result any = map[string]any{}
	var rerr *jsonrpc.Error
	if h != nil {
		result, rerr = h(req.Params)
	}
	if result == noReply {
		return nil
	}
	resp := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(*req.ID)}
	if rerr != nil {
		resp["error"] = rerr
	} else {
		resp["result"] = result
	}
	b, _ := json.Marshal(resp)
	w.inject(b)
	return nil
}

func (w *fakeWire) inject(b []byte) {
	select {
	case w.inbox <- b:
	case <-w.dead:
	}
}

func (w *fakeWire) notify(method string, params any) {
	b, err := jsonrpc.NewNotification(method, params)
	if err != nil {
		panic(err)
	}
	w.inject(b)
}

func (w *fakeWire) durable(sub uint64, seq int64) {
	w.notify("event", map[string]any{"subscription_id": sub, "session_id": "ses", "kind": "durable", "envelope": envAt(seq)})
}

func (w *fakeWire) ephemeral(sub uint64, n int) {
	env := events.Envelope{ID: fmt.Sprintf("x%d", n), Type: "message.delta", Version: 1, SessionID: "ses",
		OccurredAt: time.Now().UTC(), Payload: json.RawMessage(`{}`)}
	w.notify("event", map[string]any{"subscription_id": sub, "session_id": "ses", "kind": "ephemeral", "envelope": env})
}

func (w *fakeWire) receive() ([]byte, error) {
	select {
	case b := <-w.inbox:
		return b, nil
	case <-w.dead:
		return nil, errors.New("connection reset by peer")
	}
}

func (w *fakeWire) close() error { w.kill(); return nil }
func (w *fakeWire) kill()        { w.deadOnce.Do(func() { close(w.dead) }) }

func (w *fakeWire) callsOf(method string) []json.RawMessage {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []json.RawMessage
	for _, c := range w.calls {
		if c.Method == method {
			out = append(out, c.Params)
		}
	}
	return out
}

func envAt(seq int64) events.Envelope {
	return events.Envelope{ID: fmt.Sprintf("e%d", seq), Type: "turn.started", Version: 1, SessionID: "ses",
		Sequence: seq, OccurredAt: time.Now().UTC(), Payload: json.RawMessage(`{}`)}
}

// replayStore answers events.replay from sequences 1..n.
func replayStore(n int64) func(json.RawMessage) (any, *jsonrpc.Error) {
	return func(p json.RawMessage) (any, *jsonrpc.Error) {
		var q struct {
			After int64 `json:"after"`
			Limit int   `json:"limit"`
		}
		_ = json.Unmarshal(p, &q)
		var out []events.Envelope
		for s := q.After + 1; s <= n && (q.Limit <= 0 || len(out) < q.Limit); s++ {
			out = append(out, envAt(s))
		}
		cur := q.After
		if len(out) > 0 {
			cur = out[len(out)-1].Sequence
		}
		return map[string]any{"events": out, "cursor": cur}, nil
	}
}

func subscribeAs(id uint64) func(json.RawMessage) (any, *jsonrpc.Error) {
	return func(json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"subscription_id": id, "cursor": 0}, nil
	}
}

func openStream(t *testing.T, w *fakeWire, opts Options, buffer int) (*Client, *EventStream) {
	t.Helper()
	c := New(w, opts)
	t.Cleanup(func() { _ = c.Close() })
	s, err := c.Subscribe(context.Background(), "ses", 0, buffer)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

// readSeqs reads n durable events and returns their sequences.
func readSeqs(t *testing.T, s *EventStream, n int) []int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out []int64
	for len(out) < n {
		env, ok := s.Next(ctx)
		if !ok {
			t.Fatalf("stream ended after %v (err=%v)", out, s.Err())
		}
		if env.Sequence > 0 {
			out = append(out, env.Sequence)
		}
	}
	return out
}

func expectContiguous(t *testing.T, got []int64, from int64) {
	t.Helper()
	for i, seq := range got {
		if seq != from+int64(i) {
			t.Fatalf("sequence %d at index %d, want %d (got %v)", seq, i, from+int64(i), got)
		}
	}
}

func expectQuiet(t *testing.T, s *EventStream) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if env, ok := s.Next(ctx); ok {
		t.Fatalf("unexpected extra event %+v", env)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestStreamSlowConsumerLosesNothing(t *testing.T) {
	w := newFakeWire()
	w.handle("events.subscribe", subscribeAs(1))
	w.handle("runtime.health", func(json.RawMessage) (any, *jsonrpc.Error) { return map[string]any{"status": "ok"}, nil })
	c, s := openStream(t, w, Options{}, 4)
	const n = 2000 // far beyond C (16) and the ephemeral backlog
	for i := int64(1); i <= n; i++ {
		w.durable(1, i)
	}
	// The connection reader is not blocked by the idle consumer: it queues
	// every frame and keeps answering RPCs.
	eventually(t, "reader queued all frames", func() bool { return s.received.Load() == n })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := c.Health(ctx); err != nil {
		t.Fatalf("RPC blocked behind a slow consumer: %v", err)
	}
	time.Sleep(50 * time.Millisecond) // consumer is slow
	got := readSeqs(t, s, n)
	expectContiguous(t, got, 1)
	if s.Dropped() != 0 || s.Err() != nil || s.Cursor() != n {
		t.Fatalf("dropped=%d err=%v cursor=%d", s.Dropped(), s.Err(), s.Cursor())
	}
}

func TestStreamDeduplicatesBySequence(t *testing.T) {
	w := newFakeWire()
	w.handle("events.subscribe", subscribeAs(1))
	_, s := openStream(t, w, Options{}, 16)
	for _, seq := range []int64{1, 2, 2, 1, 3} {
		w.durable(1, seq)
	}
	expectContiguous(t, readSeqs(t, s, 3), 1)
	w.durable(1, 3)
	w.durable(1, 4)
	expectContiguous(t, readSeqs(t, s, 1), 4)
	expectQuiet(t, s)
}

func TestStreamBackfillsGapsViaReplay(t *testing.T) {
	w := newFakeWire()
	w.handle("events.subscribe", subscribeAs(1))
	w.handle("events.replay", replayStore(6))
	_, s := openStream(t, w, Options{}, 16)
	w.durable(1, 1)
	w.durable(1, 2)
	w.durable(1, 5) // 3 and 4 missing
	w.durable(1, 4) // late duplicate of a backfilled event
	w.durable(1, 6)
	expectContiguous(t, readSeqs(t, s, 6), 1)
	expectQuiet(t, s)
	calls := w.callsOf("events.replay")
	if len(calls) == 0 || !strings.Contains(string(calls[0]), `"after":2`) {
		t.Fatalf("replay calls = %s", calls)
	}
	if s.Resubscribes() != 0 {
		t.Fatal("backfill must not resubscribe")
	}
}

func TestStreamGapNoticeResubscribesFromCursor(t *testing.T) {
	w := newFakeWire()
	var mu sync.Mutex
	subs := 0
	w.handle("events.subscribe", func(p json.RawMessage) (any, *jsonrpc.Error) {
		mu.Lock()
		subs++
		n := subs
		mu.Unlock()
		if n == 1 {
			return map[string]any{"subscription_id": 1, "cursor": 0}, nil
		}
		var q struct {
			Cursor int64 `json:"cursor"`
		}
		_ = json.Unmarshal(p, &q)
		// Replay frames race ahead of the response (orphan path).
		for seq := q.Cursor + 1; seq <= 6; seq++ {
			w.durable(2, seq)
		}
		return map[string]any{"subscription_id": 2, "cursor": q.Cursor}, nil
	})
	_, s := openStream(t, w, Options{}, 16)
	w.durable(1, 1)
	w.durable(1, 2)
	expectContiguous(t, readSeqs(t, s, 2), 1)
	w.notify("events.gap", map[string]any{"subscription_id": 1, "session_id": "ses", "expected": 3, "got": 5, "cursor": 2})
	w.durable(1, 9) // stale frame of the ended subscription
	expectContiguous(t, readSeqs(t, s, 4), 3)
	expectQuiet(t, s)
	if s.SubscriptionID() != 2 || s.Resubscribes() != 1 {
		t.Fatalf("id=%d resubscribes=%d", s.SubscriptionID(), s.Resubscribes())
	}
	calls := w.callsOf("events.subscribe")
	if len(calls) != 2 || !strings.Contains(string(calls[1]), `"cursor":2`) {
		t.Fatalf("subscribe calls = %s", calls)
	}
	if len(w.callsOf("events.unsubscribe")) != 0 {
		t.Fatal("a subscription the server ended must not be unsubscribed")
	}
}

func TestStreamUnbackfillableGapResubscribes(t *testing.T) {
	w := newFakeWire()
	w.handle("events.replay", func(json.RawMessage) (any, *jsonrpc.Error) {
		return nil, jsonrpc.InternalError("store unavailable")
	})
	var mu sync.Mutex
	subs := 0
	w.handle("events.subscribe", func(p json.RawMessage) (any, *jsonrpc.Error) {
		mu.Lock()
		subs++
		n := subs
		mu.Unlock()
		if n == 1 {
			return map[string]any{"subscription_id": 1, "cursor": 0}, nil
		}
		for seq := int64(2); seq <= 4; seq++ {
			w.durable(2, seq)
		}
		return map[string]any{"subscription_id": 2, "cursor": 1}, nil
	})
	_, s := openStream(t, w, Options{}, 16)
	w.durable(1, 1)
	w.durable(1, 3)
	expectContiguous(t, readSeqs(t, s, 4), 1)
	un := w.callsOf("events.unsubscribe")
	if len(un) != 1 || !strings.Contains(string(un[0]), `"subscription_id":1`) {
		t.Fatalf("old subscription must be unsubscribed: %s", un)
	}
}

func TestStreamResubscribeFailureSurfaces(t *testing.T) {
	w := newFakeWire()
	w.handle("events.replay", func(json.RawMessage) (any, *jsonrpc.Error) { return nil, jsonrpc.InternalError("down") })
	var mu sync.Mutex
	subs := 0
	w.handle("events.subscribe", func(json.RawMessage) (any, *jsonrpc.Error) {
		mu.Lock()
		defer mu.Unlock()
		subs++
		if subs == 1 {
			return map[string]any{"subscription_id": 1}, nil
		}
		return nil, jsonrpc.Unavailable("shutting down")
	})
	_, s := openStream(t, w, Options{}, 16)
	w.durable(1, 1)
	w.durable(1, 5)
	expectContiguous(t, readSeqs(t, s, 1), 1)
	if _, ok := s.Next(context.Background()); ok {
		t.Fatal("stream must end")
	}
	var sce *StreamClosedError
	if !errors.As(s.Err(), &sce) || !errors.Is(s.Err(), ErrStreamGap) || sce.Cursor != 1 {
		t.Fatalf("err = %v", s.Err())
	}
}

func TestStreamServerClosedNotice(t *testing.T) {
	w := newFakeWire()
	w.handle("events.subscribe", subscribeAs(1))
	_, s := openStream(t, w, Options{}, 16)
	w.durable(1, 1)
	w.notify("events.closed", map[string]any{"subscription_id": 1, "session_id": "ses", "reason": "store failure", "cursor": 1})
	expectContiguous(t, readSeqs(t, s, 1), 1)
	if _, ok := s.Next(context.Background()); ok {
		t.Fatal("stream must end after events.closed")
	}
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Done not closed")
	}
	var sce *StreamClosedError
	err := s.Err()
	if !errors.As(err, &sce) || !errors.Is(err, ErrSubscriptionClosed) || sce.Cursor != 1 ||
		!strings.Contains(sce.Reason, "store failure") || sce.SessionID != "ses" {
		t.Fatalf("err = %#v", err)
	}
	// Frames after the close are ignored (retired subscription).
	w.durable(1, 2)
}

func TestStreamOverflowClosesWithCursor(t *testing.T) {
	w := newFakeWire()
	w.handle("events.subscribe", subscribeAs(1))
	_, s := openStream(t, w, Options{MaxPendingEvents: 10}, 1)
	// A prefix reaches C first (the idle consumer leaves it buffered).
	for i := int64(1); i <= 5; i++ {
		w.durable(1, i)
	}
	eventually(t, "prefix handed to C", func() bool { return s.cursor.Load() == 5 })
	for i := int64(6); i <= 200; i++ {
		w.durable(1, i)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("overflow must end the stream")
	}
	var got []int64
	for {
		env, ok := s.Next(context.Background())
		if !ok {
			break
		}
		got = append(got, env.Sequence)
	}
	expectContiguous(t, got, 1)
	var sce *StreamClosedError
	err := s.Err()
	if !errors.As(err, &sce) || !errors.Is(err, ErrStreamOverflow) {
		t.Fatalf("err = %v", err)
	}
	// Resuming after Cursor loses nothing and duplicates nothing.
	if len(got) < 5 || sce.Cursor != got[len(got)-1] {
		t.Fatalf("cursor %d does not match last delivered %v", sce.Cursor, got)
	}
	eventually(t, "server unsubscribe", func() bool { return len(w.callsOf("events.unsubscribe")) == 1 })
}

func TestEphemeralDroppedUnderPressureDurableKept(t *testing.T) {
	w := newFakeWire()
	w.handle("events.subscribe", subscribeAs(1))
	_, s := openStream(t, w, Options{}, 1)
	for i := 0; i < ephemeralBacklog+200; i++ {
		w.ephemeral(1, i)
	}
	w.durable(1, 1)
	eventually(t, "ephemeral drops", func() bool { return s.Dropped() > 0 })
	expectContiguous(t, readSeqs(t, s, 1), 1)
	if s.Err() != nil {
		t.Fatal(s.Err())
	}
}

func TestConnectionLossEndsStreamsAndCalls(t *testing.T) {
	w := newFakeWire()
	w.handle("events.subscribe", subscribeAs(1))
	w.handle("slow.method", func(json.RawMessage) (any, *jsonrpc.Error) { return noReply, nil })
	c, s := openStream(t, w, Options{}, 16)
	w.durable(1, 1)
	expectContiguous(t, readSeqs(t, s, 1), 1)

	callErr := make(chan error, 1)
	go func() { callErr <- c.Do(context.Background(), "slow.method", map[string]any{}, nil) }()
	eventually(t, "call in flight", func() bool { return len(w.callsOf("slow.method")) == 1 })
	w.kill()

	select {
	case err := <-callErr:
		if !errors.Is(err, ErrConnectionLost) || !errors.Is(err, ErrClosed) {
			t.Fatalf("pending call err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending call not failed on connection loss")
	}
	if _, ok := s.Next(context.Background()); ok {
		t.Fatal("stream must end on connection loss")
	}
	if !errors.Is(s.Err(), ErrConnectionLost) {
		t.Fatalf("stream err = %v", s.Err())
	}
	var sce *StreamClosedError
	if !errors.As(s.Err(), &sce) || sce.Cursor != 1 {
		t.Fatalf("stream err = %#v", s.Err())
	}
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		t.Fatal("client Done not closed")
	}
	if !errors.Is(c.Err(), ErrConnectionLost) {
		t.Fatalf("client err = %v", c.Err())
	}
	if err := c.Do(context.Background(), "x", nil, nil); !errors.Is(err, ErrConnectionLost) {
		t.Fatalf("Do after loss = %v", err)
	}
}

func TestUnsubscribeAndCloseAreNormal(t *testing.T) {
	w := newFakeWire()
	var mu sync.Mutex
	next := uint64(0)
	w.handle("events.subscribe", func(json.RawMessage) (any, *jsonrpc.Error) {
		mu.Lock()
		defer mu.Unlock()
		next++
		return map[string]any{"subscription_id": next}, nil
	})
	c := New(w, Options{})
	s1, err := c.Subscribe(context.Background(), "ses", 0, 4)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := c.Subscribe(context.Background(), "ses", 0, 4)
	if err != nil {
		t.Fatal(err)
	}
	// Frames that raced ahead of registration are delivered (orphans).
	w.durable(2, 1)
	expectContiguous(t, readSeqs(t, s2, 1), 1)

	s1.Unsubscribe()
	if _, ok := s1.Next(context.Background()); ok || s1.Err() != nil {
		t.Fatalf("unsubscribe: err=%v", s1.Err())
	}
	if un := w.callsOf("events.unsubscribe"); len(un) != 1 || !strings.Contains(string(un[0]), `"subscription_id":1`) {
		t.Fatalf("unsubscribe calls = %s", un)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Next(context.Background()); ok || s2.Err() != nil {
		t.Fatalf("close: err=%v", s2.Err())
	}
	if c.Err() != ErrClosed {
		t.Fatalf("client err after Close = %v", c.Err())
	}
	if _, err := c.Subscribe(context.Background(), "ses", 0, 4); !errors.Is(err, ErrClosed) {
		t.Fatalf("subscribe after close = %v", err)
	}
}

func TestOrphanFramesBeforeSubscribeResponse(t *testing.T) {
	w := newFakeWire()
	w.handle("events.subscribe", func(json.RawMessage) (any, *jsonrpc.Error) {
		for seq := int64(1); seq <= 3; seq++ {
			w.durable(7, seq)
		}
		return map[string]any{"subscription_id": 7}, nil
	})
	_, s := openStream(t, w, Options{}, 4)
	expectContiguous(t, readSeqs(t, s, 3), 1)
	w.durable(7, 4)
	expectContiguous(t, readSeqs(t, s, 1), 4)
}

func paramsOf(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestTypedHelpersSerializeParams(t *testing.T) {
	w := newFakeWire()
	w.handle("session.configure", func(json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"id": "ses_1", "kind": "fork", "parent_session_id": "ses_0", "forked_from_turn_id": "trn_0",
			"config": map[string]string{"model": "m2"}}, nil
	})
	submits := 0
	w.handle("turn.submit", func(p json.RawMessage) (any, *jsonrpc.Error) {
		submits++
		if !strings.Contains(string(p), `"queue":true`) {
			return nil, jsonrpc.Conflict("session busy")
		}
		return map[string]any{"id": "trn_2", "status": "QUEUED", "source": "user"}, nil
	})
	w.handle("turn.queue.list", func(json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"turns": []any{map[string]any{"id": "trn_2", "status": "QUEUED"}, map[string]any{"id": "trn_3", "status": "QUEUED"}}}, nil
	})
	w.handle("turn.queue.remove", func(json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"id": "trn_2", "status": "CANCELLED"}, nil
	})
	w.handle("session.list", func(json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"sessions": []any{map[string]any{"id": "ses_9", "kind": "subagent", "parent_session_id": "ses_0", "parent_call_id": "call_1"}}}, nil
	})
	w.handle("session.get", func(json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"id": "ses_1", "kind": "primary"}, nil
	})
	c := New(w, Options{})
	defer c.Close()
	ctx := context.Background()

	sess, err := c.SessionConfigure(ctx, "ses_1", ConfigureOptions{Model: String("m2"), Effort: String("")})
	if err != nil {
		t.Fatal(err)
	}
	if sess.Kind != "fork" || sess.ParentSessionID != "ses_0" || sess.ForkedFromTurnID != "trn_0" || sess.Config["model"] != "m2" {
		t.Fatalf("session = %+v", sess)
	}
	p := paramsOf(t, w.callsOf("session.configure")[0])
	if len(p) != 3 || p["session_id"] != "ses_1" || p["model"] != "m2" || p["effort"] != "" {
		t.Fatalf("configure params = %v", p)
	}

	if _, err := c.TurnSubmitWith(ctx, "ses_1", "hi", SubmitOptions{}); !IsConflict(err) {
		t.Fatalf("busy submit without queue = %v", err)
	}
	p = paramsOf(t, w.callsOf("turn.submit")[0])
	if _, has := p["queue"]; has || len(p) != 2 {
		t.Fatalf("submit params = %v", p)
	}
	tr, err := c.TurnSubmitWith(ctx, "ses_1", "next", SubmitOptions{Queue: true, IdempotencyKey: "k"})
	if err != nil || tr.Status != "QUEUED" || tr.Source != "user" {
		t.Fatalf("queued submit = %+v %v", tr, err)
	}
	p = paramsOf(t, w.callsOf("turn.submit")[1])
	if p["queue"] != true || p["idempotency_key"] != "k" || p["input"] != "next" {
		t.Fatalf("queued submit params = %v", p)
	}

	q, err := c.TurnQueueList(ctx, "ses_1")
	if err != nil || len(q) != 2 || q[0].ID != "trn_2" {
		t.Fatalf("queue list = %+v %v", q, err)
	}
	if p := paramsOf(t, w.callsOf("turn.queue.list")[0]); p["session_id"] != "ses_1" {
		t.Fatalf("queue list params = %v", p)
	}
	rm, err := c.TurnQueueRemove(ctx, "", "trn_2")
	if err != nil || rm.Status != "CANCELLED" {
		t.Fatalf("queue remove = %+v %v", rm, err)
	}
	if p := paramsOf(t, w.callsOf("turn.queue.remove")[0]); len(p) != 1 || p["turn_id"] != "trn_2" {
		t.Fatalf("queue remove params = %v", p)
	}

	list, err := c.SessionList(ctx, SessionListOptions{Kind: "subagent", ParentSessionID: "ses_0"})
	if err != nil || len(list) != 1 || list[0].ParentCallID != "call_1" {
		t.Fatalf("session list = %+v %v", list, err)
	}
	if p := paramsOf(t, w.callsOf("session.list")[0]); len(p) != 2 || p["kind"] != "subagent" || p["parent_session_id"] != "ses_0" {
		t.Fatalf("session list params = %v", p)
	}
	if got, err := c.SessionGet(ctx, "ses_1"); err != nil || got.Kind != "primary" {
		t.Fatalf("session get = %+v %v", got, err)
	}
}
