package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

func TestWirePathsAndErrorBranches(t *testing.T) {
	// httpWire send/receive are intentionally unsupported (single-shot).
	hw := &httpWire{baseURL: "http://127.0.0.1:1", hc: &http.Client{Timeout: time.Second}}
	if err := hw.send(nil); err == nil {
		t.Fatal("http send must be unsupported")
	}
	if _, err := hw.receive(); err == nil {
		t.Fatal("http receive must be unsupported")
	}
	// post with broken server (connection refused).
	if _, err := hw.post(context.Background(), "runtime.health", nil); err == nil {
		t.Fatal("post to refused addr must fail")
	}
	// post with bad JSON response.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not-json"))
	}))
	defer ts.Close()
	bad := &httpWire{baseURL: ts.URL, hc: ts.Client()}
	if _, err := bad.post(context.Background(), "runtime.health", nil); err == nil {
		t.Fatal("bad json must fail")
	}
	// RPC error surface through doHTTP.
	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSONT(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0", "id": 1,
			"error": map[string]any{"code": -32004, "message": "denied"},
		})
	}))
	defer ts2.Close()
	c, err := DialHTTP(context.Background(), ts2.URL, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	err = c.Do(context.Background(), "x", map[string]any{}, nil)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32004 {
		t.Fatalf("rpc error: %v", err)
	}
	// Broken result JSON decode.
	ts3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSONT(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "result": 42})
	}))
	defer ts3.Close()
	c3, err := DialHTTP(context.Background(), ts3.URL, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c3.Close()
	var out map[string]any
	if err := c3.Do(context.Background(), "x", map[string]any{}, &out); err == nil {
		t.Fatal("decode mismatch must fail")
	}
}

func TestWSWireAgainstEcho(t *testing.T) {
	up := websocket.Upgrader{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var req struct {
				ID json.RawMessage `json:"id"`
			}
			_ = json.Unmarshal(data, &req)
			resp, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": "pong"})
			_ = conn.WriteMessage(websocket.TextMessage, resp)
		}
	}))
	defer ts.Close()
	c, err := DialWS(context.Background(), "ws://"+strings.TrimPrefix(ts.URL, "http://")+"/ws", Options{})
	if err != nil {
		t.Fatal(err)
	}
	var out string
	if err := c.Do(context.Background(), "ping", nil, &out); err != nil || out != "pong" {
		t.Fatalf("ws roundtrip: %v %s", err, out)
	}
	// Event notification with unknown subscription id goes to orphans and
	// is dropped on Close (no panic).
	frame, _ := jsonrpc.NewNotification("event", map[string]any{"subscription_id": 4242})
	if ws, ok := c.wire.(*wsWire); ok {
		_ = ws.send(frame)
		time.Sleep(50 * time.Millisecond)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal("double close must be safe")
	}
}

func TestEventStreamNextDone(t *testing.T) {
	s := newStream(nil, "ses", 0, 1, false)
	go s.run()
	env := events.Envelope{ID: "e1", Sequence: 1}
	s.push(streamItem{kind: itemEvent, durable: true, env: env})
	got, ok := s.Next(context.Background())
	if !ok || got.ID != "e1" {
		t.Fatalf("next: %v %v", got, ok)
	}
	if s.Cursor() != 1 {
		t.Fatal("cursor")
	}
	s.closeOnce()
	if _, ok := s.Next(context.Background()); ok {
		t.Fatal("closed stream")
	}
	if s.Err() != nil {
		t.Fatalf("normal close must leave Err nil: %v", s.Err())
	}
	s.closeOnce() // idempotent
}

func TestMaxAndHelpers(t *testing.T) {
	if max(3, 1) != 3 || max(1, 3) != 3 {
		t.Fatal("max")
	}
}

func writeJSONT(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
