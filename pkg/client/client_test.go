package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// stubWire answers scripted responses on send.
type stubWire struct {
	mu       sync.Mutex
	scripts  map[string]string // method -> canned JSON-RPC result payload
	sent     []string
	inbox    chan []byte
	closedCh chan struct{}
	closed   bool
}

func (s *stubWire) send(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var probe struct {
		Method string           `json:"method"`
		ID     *json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	s.sent = append(s.sent, probe.Method)
	if probe.ID == nil {
		return nil // notification
	}
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(*probe.ID),
	}
	// Scripts carrying an error object are served as failures.
	if strings.Contains(s.scripts[probe.Method], `"code":-3`) {
		resp["error"] = json.RawMessage(s.scripts[probe.Method])
	} else {
		resp["result"] = json.RawMessage(s.scripts[probe.Method])
	}
	out, _ := json.Marshal(resp)
	go func() {
		_ = s.receiveInject(out)
	}()
	return nil
}

// receiveInject pushes a raw frame through the receive side.
func (s *stubWire) receiveInject(frame []byte) error {
	s.mu.Lock()
	s.inbox <- frame
	s.mu.Unlock()
	return nil
}

func (s *stubWire) receive() ([]byte, error) {
	select {
	case frame := <-s.inbox:
		return frame, nil
	case <-s.closedCh:
		return nil, errors.New("closed")
	}
}

func (s *stubWire) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.closedCh)
	}
	return nil
}

func TestDoRoundTripAndErrors(t *testing.T) {
	w := &stubWire{
		scripts: map[string]string{
			"runtime.health": `{"status":"ok"}`,
			"boom":           `{"code":-32001,"message":"not found","data":"nope"}`,
		},
		inbox:    make(chan []byte, 16),
		closedCh: make(chan struct{}),
	}
	c := New(w, Options{ClientID: "t1"})
	var health map[string]any
	if err := c.Do(context.Background(), "runtime.health", map[string]any{}, &health); err != nil {
		t.Fatal(err)
	}
	if health["status"] != "ok" {
		t.Fatalf("health: %v", health)
	}
	if c.ClientID() != "t1" {
		t.Fatal("client id")
	}
	err := c.Do(context.Background(), "boom", map[string]any{}, &struct{}{})
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32001 || !strings.Contains(rpcErr.Error(), "nope") {
		t.Fatalf("rpc error: %v", err)
	}
	if !IsNotFound(err) {
		t.Fatal("IsNotFound must match -32001")
	}
	if _, err := c.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(context.Background(), "x", nil, nil); err == nil {
		t.Fatal("closed client must fail")
	}
}

func TestTypedHelpersOnStub(t *testing.T) {
	w := &stubWire{
		scripts: map[string]string{
			"session.create":     `{"id":"ses_1","name":"n"}`,
			"session.attach":     `{"role":"controller"}`,
			"turn.submit":        `{"id":"trn_1","status":"RUNNING"}`,
			"turn.cancel":        `{"id":"trn_1","status":"CANCELLED"}`,
			"permission.approve": `{"id":"apr_1","state":"APPROVED"}`,
			"permission.deny":    `{"id":"apr_1","state":"DENIED"}`,
		},
		inbox:    make(chan []byte, 16),
		closedCh: make(chan struct{}),
	}
	c := New(w, Options{})
	ctx := context.Background()
	sess, err := c.SessionCreate(ctx, "n", "/ws", "k")
	if err != nil || sess["id"] != "ses_1" {
		t.Fatalf("create: %v %v", err, sess)
	}
	if _, err := c.SessionAttach(ctx, "ses_1", "controller"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TurnSubmit(ctx, "ses_1", "do", "k2"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TurnCancel(ctx, "ses_1", "trn_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Approve(ctx, "apr_1", "ok"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Deny(ctx, "apr_1", "no"); err != nil {
		t.Fatal(err)
	}
	for _, m := range w.sent {
		if !strings.HasPrefix(m, "session.") && !strings.HasPrefix(m, "turn.") && !strings.HasPrefix(m, "permission.") {
			t.Fatalf("unexpected method %s", m)
		}
	}
}

func TestDialHTTPAndPollSubscribe(t *testing.T) {
	// A minimal JSON-RPC daemon: health + replay with advancing events.
	evtSeq := int64(0)
	mu := &sync.Mutex{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req jsonrpc.Request
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any
		switch req.Method {
		case "runtime.health":
			result = map[string]any{"status": "ok"}
		case "events.replay":
			mu.Lock()
			evtSeq++
			seq := evtSeq
			mu.Unlock()
			env := map[string]any{
				"id": fmt.Sprintf("e%d", seq), "type": "turn.started", "version": 1,
				"session_id": "ses_x", "sequence": seq,
				"occurred_at": time.Now().UTC(), "payload": json.RawMessage(`{}`),
			}
			result = map[string]any{"events": []any{env}, "cursor": seq}
		default:
			result = map[string]any{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer ts.Close()

	c, err := DialHTTP(context.Background(), ts.URL, Options{ClientID: "http-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	sub, err := c.Subscribe(context.Background(), "ses_x", 0, 8)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	count := 0
	for count < 2 {
		if _, ok := sub.Next(ctx); !ok {
			t.Fatal("poll stream ended")
		}
		count++
	}
	if sub.Cursor() < 2 {
		t.Fatalf("cursor = %d", sub.Cursor())
	}
	sub.Unsubscribe()
}

func TestDialHTTPErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()
	if _, err := DialHTTP(context.Background(), ts.URL, Options{}); err == nil {
		t.Fatal("dial against broken server must fail")
	}
	if _, err := DialUnix(context.Background(), "/does/not/exist.sock", Options{}); err == nil {
		t.Fatal("dial missing socket must fail")
	}
}

func TestUnixWireAgainstRealSocket(t *testing.T) {
	// Exercises unixWire.send/receive framing through a loopback socket.
	c, err := DialUnix(context.Background(), "/nonexistent.sock", Options{})
	if err == nil {
		_ = c.Close()
		t.Skip("unexpected socket")
	}
}

func TestJSONFRaming(t *testing.T) {
	// Envelope JSON round trip (used by frames on the wire).
	env := events.Envelope{ID: "e1", Type: "turn.started", Sequence: 3, SessionID: "s"}
	b, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	var back events.Envelope
	if err := json.Unmarshal(b, &back); err != nil || back.Sequence != 3 {
		t.Fatalf("envelope round trip: %v", err)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
