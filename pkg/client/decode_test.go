package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// PERF-WIRE-02: a response is decoded once, into the caller's type; a
// stream frame is decoded once by the read loop; params are marshalled
// once.

// daemonWire answers every request with a frame encoded exactly as
// sxh-daemon encodes it (jsonrpc.Encode of a jsonrpc.Response), from
// answer(method, params).
type daemonWire struct {
	answer   func(method string, params json.RawMessage) *jsonrpc.Response
	inbox    chan []byte
	closedCh chan struct{}
	once     sync.Once
	mu       sync.Mutex
	sent     [][]byte
}

func newDaemonWire(answer func(string, json.RawMessage) *jsonrpc.Response) *daemonWire {
	return &daemonWire{answer: answer, inbox: make(chan []byte, 64), closedCh: make(chan struct{})}
}

func (w *daemonWire) send(data []byte) error {
	w.mu.Lock()
	w.sent = append(w.sent, append([]byte(nil), data...))
	w.mu.Unlock()
	req, rerr := jsonrpc.ParseRequest(data)
	if rerr != nil {
		return rerr
	}
	resp := w.answer(req.Method, req.Params)
	if resp == nil {
		return nil
	}
	resp.ID = req.ID
	line, err := jsonrpc.Encode(resp)
	if err != nil {
		return err
	}
	w.inbox <- append(line, '\n')
	return nil
}

func (w *daemonWire) receive() ([]byte, error) {
	select {
	case f := <-w.inbox:
		return f, nil
	case <-w.closedCh:
		return nil, errors.New("closed")
	}
}

func (w *daemonWire) close() error { w.once.Do(func() { close(w.closedCh) }); return nil }

func TestFastResultCutsDaemonFrames(t *testing.T) {
	cases := []struct {
		line       string
		ok         bool
		id, result string
	}{
		{`{"jsonrpc":"2.0","id":7,"result":{"a":[1,2]}}` + "\n", true, "7", `{"a":[1,2]}`},
		{`{"jsonrpc":"2.0","id":12,"result":"x"}`, true, "12", `"x"`},
		{`{"jsonrpc":"2.0","id":3,"result":null}` + "\r\n", true, "3", `null`},
		{`{"jsonrpc":"2.0","id":3,"error":{"code":-32001,"message":"m"}}`, false, "", ""},
		{`{"id":3,"jsonrpc":"2.0","result":1}`, false, "", ""},
		{`{"jsonrpc":"2.0","id":"s","result":1}`, false, "", ""},
		{`{"jsonrpc":"2.0","method":"event","params":{}}`, false, "", ""},
		{`{"jsonrpc":"2.0","id":3,"result":}`, false, "", ""},
	}
	for _, tc := range cases {
		id, res, ok := fastResult([]byte(tc.line))
		if ok != tc.ok || string(id) != tc.id || string(res) != tc.result {
			t.Errorf("fastResult(%q) = %q, %q, %v; want %q, %q, %v", tc.line, id, res, ok, tc.id, tc.result, tc.ok)
		}
	}
}

func TestDoDecodesResultOnceIntoCallerType(t *testing.T) {
	big := uint64(1<<60 + 3) // lost by a float64 round trip
	w := newDaemonWire(func(method string, _ json.RawMessage) *jsonrpc.Response {
		switch method {
		case "big":
			return jsonrpc.NewResult(nil, map[string]any{"n": big, "s": "<a&b>"})
		case "null":
			return jsonrpc.NewResult(nil, nil)
		case "fail":
			return jsonrpc.NewErrorResponse(nil, jsonrpc.NotFound("nope"))
		}
		return jsonrpc.NewResult(nil, []int{1, 2, 3})
	})
	c := New(w, Options{ClientID: "dec"})
	defer c.Close()
	ctx := context.Background()

	var out struct {
		N uint64 `json:"n"`
		S string `json:"s"`
	}
	if err := c.Do(ctx, "big", nil, &out); err != nil {
		t.Fatal(err)
	}
	if out.N != big || out.S != "<a&b>" {
		t.Fatalf("decoded %+v, want n=%d", out, big)
	}
	var raw json.RawMessage
	if err := c.Do(ctx, "list", nil, &raw); err != nil || string(raw) != `[1,2,3]` {
		t.Fatalf("raw result %q, %v", raw, err)
	}
	keep := []int{9}
	if err := c.Do(ctx, "null", nil, &keep); err != nil || len(keep) != 1 {
		t.Fatalf("a null result leaves the target alone: %v %v", keep, err)
	}
	if err := c.Do(ctx, "list", nil, nil); err != nil {
		t.Fatal(err)
	}
	err := c.Do(ctx, "fail", nil, &raw)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || !IsNotFound(err) {
		t.Fatalf("error response: %v", err)
	}
	var wrong struct {
		N string `json:"n"`
	}
	if err := c.Do(ctx, "big", nil, &wrong); err == nil || !strings.Contains(err.Error(), "client: decode result") {
		t.Fatalf("a result of another shape: %v", err)
	}
}

// A frame that starts like a daemon response but is malformed is
// answered with "bad response", as the full decode reports it.
func TestDoBadResponseFrame(t *testing.T) {
	w := newDaemonWire(func(string, json.RawMessage) *jsonrpc.Response { return nil })
	c := New(w, Options{ClientID: "bad"})
	defer c.Close()
	done := make(chan error, 1)
	go func() {
		var v map[string]any
		done <- c.Do(context.Background(), "x", nil, &v)
	}()
	waitSent(t, w, 1)
	w.inbox <- []byte(`{"jsonrpc":"2.0","id":1,"result":{"a":1},"error":5}` + "\n")
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "client: bad response") {
			t.Fatalf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
	}
}

func waitSent(t *testing.T, w *daemonWire, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		got := len(w.sent)
		w.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("fewer than %d requests sent", n)
}

// The request line carries the params marshalled once, with the keys
// in the order of the former map encoding.
func TestEncodeRequestMatchesMapEncoding(t *testing.T) {
	for _, params := range []any{
		map[string]any{"session_id": "s", "html": "<b>&", "n": 3},
		nil,
		json.RawMessage(`{ "a" : 1 }`),
		struct {
			X []string `json:"x"`
		}{X: []string{"y"}},
	} {
		p, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": int64(42), "method": "a.b", "params": params})
		if got := encodeRequest(42, "a.b", p); !bytes.Equal(got, want) {
			t.Errorf("encodeRequest = %s, want %s", got, want)
		}
	}
}

// Stream frames and other notifications are routed as before.
func TestReadLoopRoutesNotifications(t *testing.T) {
	var gotMethod string
	var gotParams json.RawMessage
	notified := make(chan struct{}, 1)
	w := newDaemonWire(func(method string, _ json.RawMessage) *jsonrpc.Response {
		if method == "events.subscribe" {
			return jsonrpc.NewResult(nil, map[string]any{"subscription_id": 5, "cursor": 0})
		}
		return nil
	})
	c := New(w, Options{ClientID: "n", OnNotification: func(m string, p json.RawMessage) {
		gotMethod, gotParams = m, append(json.RawMessage(nil), p...)
		notified <- struct{}{}
	}})
	defer c.Close()

	s, err := c.Subscribe(context.Background(), "ses_1", 0, 16)
	if err != nil {
		t.Fatal(err)
	}
	env := events.Envelope{ID: "e1", Type: "message.delta", SessionID: "ses_1", Payload: json.RawMessage(`{"delta":"hi"}`)}
	frame, _ := jsonrpc.NewNotification("event", map[string]any{"subscription_id": 5, "kind": "ephemeral", "envelope": env})
	w.inbox <- frame
	select {
	case got := <-s.C:
		if got.Type != "message.delta" || string(got.Payload) != `{"delta":"hi"}` {
			t.Fatalf("event %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event not routed")
	}

	other, _ := jsonrpc.NewNotification("client.prefs.changed", map[string]any{"kind": 3, "keys": []string{"a"}})
	w.inbox <- other
	select {
	case <-notified:
		if gotMethod != "client.prefs.changed" || string(gotParams) != `{"keys":["a"],"kind":3}` {
			t.Fatalf("notification %s %s", gotMethod, gotParams)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("notification not delivered")
	}
}

// ---- benchmarks (only with -bench) ----

// cpuNow is the process CPU time (user + system).
func cpuNow() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func historyResponse(n int) []byte {
	type item struct {
		ID        string          `json:"id"`
		SessionID string          `json:"session_id"`
		TurnID    string          `json:"turn_id"`
		Type      string          `json:"type"`
		Content   json.RawMessage `json:"content"`
		Seq       int64           `json:"seq"`
		CreatedAt time.Time       `json:"created_at"`
	}
	md := strings.Repeat("Some **markdown** text with `code`\n```go\nfunc f() int { return 42 }\n```\n", 12)
	c, _ := json.Marshal(map[string]any{"text": md})
	items := make([]item, n)
	for i := range items {
		items[i] = item{ID: fmt.Sprintf("item_%06d", i), SessionID: "ses_x", TurnID: "turn_x", Type: "assistant_message", Content: c, Seq: int64(i + 1), CreatedAt: time.Now()}
	}
	line, _ := jsonrpc.Encode(jsonrpc.NewResult(json.RawMessage("1"), map[string]any{"items": items}))
	return append(line, '\n')
}

type benchItem struct {
	ID        string          `json:"id"`
	SessionID string          `json:"session_id"`
	TurnID    string          `json:"turn_id"`
	Type      string          `json:"type"`
	Content   json.RawMessage `json:"content"`
	Seq       int64           `json:"seq"`
	CreatedAt time.Time       `json:"created_at"`
}

// lineWire answers every request with one prepared line (the request
// id is reset to 1 before each call).
type lineWire struct {
	line  []byte
	inbox chan []byte
	done  chan struct{}
}

func (w *lineWire) send([]byte) error {
	// A copy, as a socket read gives a fresh buffer per frame.
	w.inbox <- append([]byte(nil), w.line...)
	return nil
}
func (w *lineWire) receive() ([]byte, error) {
	select {
	case f := <-w.inbox:
		return f, nil
	case <-w.done:
		return nil, errors.New("closed")
	}
}
func (w *lineWire) close() error { close(w.done); return nil }

// BenchmarkClientDoHistory compares Client.Do on a conversation.history
// answer of n items with one direct json.Unmarshal of the same line
// (PRD-02 budget: sdk within 1.2x of direct).
func BenchmarkClientDoHistory(b *testing.B) {
	for _, n := range []int{1000, 5000} {
		line := historyResponse(n)
		b.Run(fmt.Sprintf("sdk/%d", n), func(b *testing.B) {
			w := &lineWire{line: line, inbox: make(chan []byte, 1), done: make(chan struct{})}
			c := New(w, Options{ClientID: "bench"})
			defer c.Close()
			b.SetBytes(int64(len(line)))
			b.ReportAllocs()
			cpu := cpuNow()
			for i := 0; i < b.N; i++ {
				c.nextID.Store(0)
				var out struct {
					Items []benchItem `json:"items"`
				}
				if err := c.Do(context.Background(), "conversation.history", nil, &out); err != nil || len(out.Items) != n {
					b.Fatalf("%v (%d items)", err, len(out.Items))
				}
			}
			b.ReportMetric(float64(cpuNow()-cpu)/float64(b.N), "cpu-ns/op")
		})
		b.Run(fmt.Sprintf("direct/%d", n), func(b *testing.B) {
			b.SetBytes(int64(len(line)))
			b.ReportAllocs()
			cpu := cpuNow()
			for i := 0; i < b.N; i++ {
				// The copy a socket read makes, as in the sdk run.
				buf := append([]byte(nil), line...)
				var r struct {
					Result struct {
						Items []benchItem `json:"items"`
					} `json:"result"`
				}
				if err := json.Unmarshal(buf, &r); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(cpuNow()-cpu)/float64(b.N), "cpu-ns/op")
		})
	}
}

// BenchmarkReadLoopDelta is the read loop's cost per message.delta frame
// (one decode, routed to its stream).
func BenchmarkReadLoopDelta(b *testing.B) {
	p, _ := json.Marshal(map[string]any{"turn_id": "turn_01JABCDEFGHJKMNPQRSTVWXYZ", "iteration": 1,
		"item_id": "item_01JABCDEFGHJKMNPQRSTVWXYZ", "kind": "text", "index": 7, "attempt": 1, "delta": " fox"})
	env := events.Envelope{ID: "evt_01JABCDEFGHJKMNPQRSTVWXYZ", Type: "message.delta", Version: 1,
		SessionID: "ses_0123456789abcdef0123456789abcdef", OccurredAt: time.Now().UTC(), Payload: p}
	frame, _ := jsonrpc.NewNotification("event", map[string]any{"subscription_id": 3, "session_id": env.SessionID, "kind": "ephemeral", "envelope": env})
	w := &lineWire{inbox: make(chan []byte, 1), done: make(chan struct{})}
	c := New(w, Options{ClientID: "bench"})
	defer c.Close()
	c.subsMu.Lock()
	c.retired[3] = struct{}{} // routed and dropped: measures the decode
	c.subsMu.Unlock()
	b.ReportAllocs()
	cpu := cpuNow()
	for i := 0; i < b.N; i++ {
		c.handleFrame(frame)
	}
	b.ReportMetric(float64(cpuNow()-cpu)/float64(b.N), "cpu-ns/op")
}
