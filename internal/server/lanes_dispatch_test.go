package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// laneConn starts a Unix transport with extra test routes (on this
// server only) and dials it.
func laneConn(t *testing.T, extra ...RouteSpec) (net.Conn, *bufio.Reader) {
	t.Helper()
	d := newTestDaemon(t)
	for _, spec := range extra {
		d.Srv.specs[spec.Method] = spec
	}
	sock := filepath.Join(d.Dir, "lane.sock")
	ut := NewUnixTransport(d.Srv, sock)
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ut.Stop(context.Background()) })
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn, bufio.NewReader(conn)
}

func writeLines(t *testing.T, conn net.Conn, reqs ...string) {
	t.Helper()
	var b []byte
	for _, r := range reqs {
		b = append(b, r...)
		b = append(b, '\n')
	}
	if _, err := conn.Write(b); err != nil {
		t.Fatal(err)
	}
}

// readID reads the next response and returns its id.
func readID(t *testing.T, conn net.Conn, r *bufio.Reader) int {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			t.Fatalf("no answer: %v", err)
		}
		var f struct {
			ID     *int            `json:"id"`
			Error  json.RawMessage `json:"error"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(line, &f) == nil && f.ID != nil && f.Method == "" {
			if len(f.Error) > 0 {
				t.Fatalf("request %d failed: %s", *f.ID, line)
			}
			return *f.ID
		}
	}
}

// PERF-WIRE-01: a read on the read lane is answered while a slow read
// sent before it on the same connection still runs (it used to wait
// for it: W1, up to 1.4 s behind session.context).
func TestReadLaneAnswersBehindSlowRead(t *testing.T) {
	release := make(chan struct{})
	slow := RouteSpec{Method: "test.slow_read", ReadOnly: true, Handler: func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return map[string]any{}, nil
	}}
	conn, r := laneConn(t, slow)
	writeLines(t, conn,
		`{"jsonrpc":"2.0","id":1,"method":"test.slow_read","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"runtime.health","params":{}}`)
	if id := readID(t, conn, r); id != 2 {
		t.Fatalf("first answer %d, want runtime.health's (2) while the slow read runs", id)
	}
	close(release)
	if id := readID(t, conn, r); id != 1 {
		t.Fatalf("second answer %d, want 1", id)
	}
}

// A read sent after an ordered request starts once that request has
// its answer: read-after-write on one connection is unchanged.
func TestReadLaneKeepsReadAfterWrite(t *testing.T) {
	var written atomic.Bool
	var sawWrite atomic.Bool
	write := RouteSpec{Method: "test.write", Handler: func(context.Context, json.RawMessage) (any, *jsonrpc.Error) {
		time.Sleep(20 * time.Millisecond) // a read that overtook it would run meanwhile
		written.Store(true)
		return map[string]any{}, nil
	}}
	read := RouteSpec{Method: "test.read", ReadOnly: true, Handler: func(context.Context, json.RawMessage) (any, *jsonrpc.Error) {
		sawWrite.Store(written.Load())
		return map[string]any{}, nil
	}}
	conn, r := laneConn(t, write, read)
	writeLines(t, conn,
		`{"jsonrpc":"2.0","id":1,"method":"test.write","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"test.read","params":{}}`)
	if a, b := readID(t, conn, r), readID(t, conn, r); a != 1 || b != 2 {
		t.Fatalf("answers %d, %d; want 1, 2", a, b)
	}
	if !sawWrite.Load() {
		t.Fatal("the read ran before the ordered write before it had finished")
	}
}

// The read lane is bounded per connection and separate from the
// Concurrent pool: reads still run while MaxConcurrentPerConn long
// calls hold every Concurrent slot.
func TestReadLaneNotBlockedByConcurrentCalls(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	long := RouteSpec{Method: "test.long", Concurrent: true, Handler: func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return map[string]any{}, nil
	}}
	conn, r := laneConn(t, long)
	var reqs []string
	for i := 0; i < MaxConcurrentPerConn; i++ {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 100 + i, "method": "test.long", "params": map[string]any{}})
		reqs = append(reqs, string(b))
	}
	reqs = append(reqs, `{"jsonrpc":"2.0","id":7,"method":"runtime.health","params":{}}`)
	writeLines(t, conn, reqs...)
	if id := readID(t, conn, r); id != 7 {
		t.Fatalf("first answer %d, want runtime.health's (7)", id)
	}
}
