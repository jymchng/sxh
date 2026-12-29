package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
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

// blockingRoute is a test route whose handler records its call and
// waits until release is closed (or a 5 s guard).
func blockingRoute(method string, readOnly bool, started chan<- string, release <-chan struct{}) RouteSpec {
	return RouteSpec{Method: method, ReadOnly: readOnly, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			Tag string `json:"tag"`
		}
		_ = json.Unmarshal(params, &p)
		if started != nil {
			started <- p.Tag
		}
		if release != nil {
			select {
			case <-release:
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
		return map[string]any{}, nil
	}}
}

// PERF-WIRE-10 (D3): a read and a write of session B are answered while
// a slow write of session A, sent before them on the same connection,
// still runs.
func TestLanesOtherSessionNotBehindSlowWrite(t *testing.T) {
	release := make(chan struct{})
	started := make(chan string, 8)
	conn, r := laneConn(t,
		blockingRoute("test.slow_write", false, started, release),
		blockingRoute("test.write", false, nil, nil),
		blockingRoute("test.read", true, nil, nil))
	writeLines(t, conn, `{"jsonrpc":"2.0","id":1,"method":"test.slow_write","params":{"session_id":"A","tag":"a"}}`)
	<-started
	t0 := time.Now()
	writeLines(t, conn,
		`{"jsonrpc":"2.0","id":2,"method":"test.read","params":{"session_id":"B"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"test.write","params":{"session_id":"B"}}`)
	got := map[int]bool{readID(t, conn, r): true, readID(t, conn, r): true}
	t.Logf("read and write of B answered %v after being sent, behind a running write of A", time.Since(t0))
	if !got[2] || !got[3] {
		t.Fatalf("answers %v, want 2 and 3 while A's write runs", got)
	}
	close(release)
	if id := readID(t, conn, r); id != 1 {
		t.Fatalf("answer %d, want 1", id)
	}
}

// The ordered requests of one session run one at a time, in order, and
// a read of the session sent after a write sees the write (its answer
// comes after the write's).
func TestLanesSessionOrderAndReadAfterWrite(t *testing.T) {
	var mu sync.Mutex
	var log []string
	rec := func(method string, readOnly bool) RouteSpec {
		return RouteSpec{Method: method, ReadOnly: readOnly, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Tag string `json:"tag"`
			}
			_ = json.Unmarshal(params, &p)
			mu.Lock()
			log = append(log, "start "+p.Tag)
			mu.Unlock()
			if !readOnly {
				time.Sleep(10 * time.Millisecond) // an overtaking request would start meanwhile
			}
			mu.Lock()
			log = append(log, "end "+p.Tag)
			mu.Unlock()
			return map[string]any{}, nil
		}}
	}
	conn, r := laneConn(t, rec("test.write", false), rec("test.read", true))
	writeLines(t, conn,
		`{"jsonrpc":"2.0","id":1,"method":"test.write","params":{"session_id":"S","tag":"w1"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"test.write","params":{"session_id":"S","tag":"w2"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"test.read","params":{"session_id":"S","tag":"r"}}`)
	for want := 1; want <= 3; want++ {
		if id := readID(t, conn, r); id != want {
			t.Fatalf("answer %d, want %d (one session's answers in order)", id, want)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"start w1", "end w1", "start w2", "end w2", "start r", "end r"}
	if fmt.Sprint(log) != fmt.Sprint(want) {
		t.Fatalf("ran %v, want %v", log, want)
	}
}

// A request without a session (the connection-wide lane) runs after
// every ordered request read before it, and every request read after
// it, of any session, waits for it.
func TestLanesConnectionWideBarrier(t *testing.T) {
	release := make(chan struct{})
	started := make(chan string, 8)
	conn, r := laneConn(t,
		blockingRoute("test.slow_write", false, started, release),
		blockingRoute("test.write", false, started, nil),
		blockingRoute("test.read", true, started, nil))
	writeLines(t, conn,
		`{"jsonrpc":"2.0","id":1,"method":"test.slow_write","params":{"session_id":"A","tag":"a"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"test.write","params":{"tag":"global"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"test.read","params":{"session_id":"B","tag":"b"}}`)
	if tag := <-started; tag != "a" {
		t.Fatalf("first started %q, want a", tag)
	}
	select {
	case tag := <-started:
		t.Fatalf("%q started while the write of A, read before the connection-wide write, runs", tag)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if a, b := <-started, <-started; a != "global" || b != "b" {
		t.Fatalf("then started %q, %q; want global, b", a, b)
	}
	for want := 1; want <= 3; want++ {
		if id := readID(t, conn, r); id != want {
			t.Fatalf("answer %d, want %d", id, want)
		}
	}
}

// Ordered requests already read still run when the client closes its
// end (as the reader used to finish them before seeing EOF).
func TestLanesDrainOrderedAtClose(t *testing.T) {
	ran := make(chan string, 4)
	conn, _ := laneConn(t, blockingRoute("test.write", false, ran, nil))
	writeLines(t, conn,
		`{"jsonrpc":"2.0","id":1,"method":"test.write","params":{"session_id":"A","tag":"1"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"test.write","params":{"session_id":"A","tag":"2"}}`)
	_ = conn.Close()
	for _, want := range []string{"1", "2"} {
		select {
		case got := <-ran:
			if got != want {
				t.Fatalf("ran %q, want %q", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("write %s never ran after the client closed", want)
		}
	}
}

// The session key comes from params.session_id, else the session of a
// session socket.
func TestLaneSessionKey(t *testing.T) {
	ci := &ConnInfo{}
	for params, want := range map[string]string{
		`{"session_id":"s1","x":1}`:     "s1",
		`{"x":{"session_id":"nested"}}`: "",
		`{}`:                            "",
		``:                              "",
		`[1,2]`:                         "",
	} {
		if got := ci.sessionKey(json.RawMessage(params)); got != want {
			t.Errorf("sessionKey(%s) = %q, want %q", params, got, want)
		}
	}
	ci.scope = "sock"
	if got := ci.sessionKey(json.RawMessage(`{}`)); got != "sock" {
		t.Errorf("session socket key %q, want sock", got)
	}
}

// An ordered route with a Timeout of its own is bounded by it, not by
// DefaultRequestTimeout, and turn.submit has one above the application's
// bound of a turn's start: a print run whose MCP server never listed its
// tools (held for the 30 s start-up timeout, as Claude Code holds the
// turn) got "timeout" for a turn that then ran.
func TestOrderedRouteHasItsOwnTimeout(t *testing.T) {
	quick := RouteSpec{Method: "test.quick_bound", Timeout: 150 * time.Millisecond, Handler: func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
		start := time.Now()
		<-ctx.Done()
		return map[string]any{"waited_ms": time.Since(start).Milliseconds()}, nil
	}}
	if quick.Lane() == LaneRead || quick.Lane() == LaneConcurrent {
		t.Fatalf("the test route is not an ordered one: lane %v", quick.Lane())
	}
	conn, r := laneConn(t, quick)
	start := time.Now()
	writeLines(t, conn, `{"jsonrpc":"2.0","id":1,"method":"test.quick_bound","params":{}}`)
	if id := readID(t, conn, r); id != 1 {
		t.Fatalf("answer %d", id)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("the route's own bound was not used: answered after %s", d)
	}

	d := newTestDaemon(t)
	spec := d.Srv.specs["turn.submit"]
	if spec.Lane() == LaneRead || spec.Lane() == LaneConcurrent {
		t.Fatalf("turn.submit is not an ordered route: lane %v", spec.Lane())
	}
	if min := 10*time.Second + application.TurnStartHookTimeout; spec.Timeout <= min || spec.Timeout <= DefaultRequestTimeout {
		t.Fatalf("turn.submit is bounded by %s, a turn's start by %s", spec.Timeout, min)
	}
}

// OWN-122: runtime.health, the client's liveness probe, is answered
// while an ordered request of the connection's session still runs. On a
// session's socket every request has the session's key, and the probe
// waited behind turn.submit, which a print run holds until its MCP
// servers have connected or failed: the client took the daemon for dead
// after 6 s and `sxh -p` ended with "submit: sxh-daemon connection
// lost".
func TestHealthNotBehindTheSessionsSlowWrite(t *testing.T) {
	release := make(chan struct{})
	started := make(chan string, 1)
	d := newTestDaemon(t)
	spec := blockingRoute("test.slow_write", false, started, release)
	d.Srv.specs[spec.Method] = spec
	sock := filepath.Join(d.Dir, "scoped.sock")
	ut := NewUnixTransport(d.Srv, sock)
	ut.scope = "ses_scoped" // as a session's socket
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ut.Stop(context.Background()) })
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	r := bufio.NewReader(conn)
	writeLines(t, conn, `{"jsonrpc":"2.0","id":1,"method":"test.slow_write","params":{"session_id":"ses_scoped","tag":"a"}}`)
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("the session's write did not start")
	}
	writeLines(t, conn, `{"jsonrpc":"2.0","id":2,"method":"runtime.health","params":{}}`)
	if id := readID(t, conn, r); id != 2 {
		t.Fatalf("answer %d, want the probe's (2) while the session's write runs", id)
	}
	close(release)
	if id := readID(t, conn, r); id != 1 {
		t.Fatalf("answer %d, want 1", id)
	}
}
