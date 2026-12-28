package server

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Per-request limits of the streaming transports.
const (
	// DefaultRequestTimeout bounds an ordered or read-lane request once
	// it runs.
	DefaultRequestTimeout = 30 * time.Second
	// DefaultConcurrentTimeout bounds a Concurrent request.
	DefaultConcurrentTimeout = 10 * time.Minute
	// MaxConcurrentPerConn bounds the Concurrent requests a connection
	// runs at once; further ones wait (on their own goroutine) for a slot.
	MaxConcurrentPerConn = 4
	// MaxReadsPerConn bounds the read-lane requests (RouteSpec.ReadOnly)
	// a connection runs at once; further ones wait (on their own
	// goroutine) for a slot. Separate from MaxConcurrentPerConn so long
	// model calls never hold back reads.
	MaxReadsPerConn = 8
	// MaxOrderedPerConn bounds the ordered requests a connection has
	// read and not yet answered, over all its lanes (PERF-WIRE-10).
	// When it is reached the connection's reader waits for one to
	// finish before it reads the next request (backpressure).
	MaxOrderedPerConn = 64
)

func init() {
	// PERF-WIRE-10 (owner decision D3): requests of a connection run in
	// parallel, ordered per session. Informational: answers already
	// carry their id.
	RegisterFeatures("concurrent_requests")
}

// lanes schedules the requests of one streaming connection
// (PERF-WIRE-10). Its fields other than inflight and wg are used only
// by the connection's reader goroutine, the only caller of dispatch.
//
// Every request waits, before it runs, for the ordered requests that
// must come before it:
//
//   - an ordered request of session S (params.session_id, or the
//     session of a session socket) runs after the ordered requests of S
//     and the connection-wide ordered requests read before it, one at a
//     time per session;
//   - an ordered request without a session (the connection-wide lane)
//     runs after every ordered request read before it, and every
//     request read after it waits for it;
//   - a read or a Concurrent call waits like an ordered request of its
//     session (or of the connection-wide lane), then runs beside the
//     others: a read sent after a write of its session sees the write.
//
// A request's turn ends once its answer is queued, so the answers of
// one lane leave in the order of the requests.
type lanes struct {
	// global is the turn of the last connection-wide ordered request
	// (nil: none, or done).
	global chan struct{}
	// tails holds, per session, the turn of its last ordered request.
	tails map[string]chan struct{}
	// inflight bounds the unanswered ordered requests.
	inflight chan struct{}
	// wg counts the unanswered ordered requests (drain at close).
	wg sync.WaitGroup
}

// pruneAt is the number of session lanes above which finished ones are
// forgotten when a new one starts.
const pruneAt = 32

func newLanes() *lanes {
	return &lanes{tails: map[string]chan struct{}{}, inflight: make(chan struct{}, MaxOrderedPerConn)}
}

// after returns the turns a request of session key (""= none) waits
// for.
func (l *lanes) after(key string) []chan struct{} {
	deps := make([]chan struct{}, 0, 2)
	if l.global != nil {
		deps = append(deps, l.global)
	}
	if key != "" {
		if t := l.tails[key]; t != nil {
			deps = append(deps, t)
		}
	}
	return deps
}

// enqueue reserves the next turn of an ordered request of session key
// ("" = the connection-wide lane): it returns the turns to wait for and
// the request's own turn, which the caller closes once its answer is
// queued.
func (l *lanes) enqueue(key string) ([]chan struct{}, chan struct{}) {
	done := make(chan struct{})
	if key == "" {
		deps := make([]chan struct{}, 0, len(l.tails)+1)
		if l.global != nil {
			deps = append(deps, l.global)
		}
		for k, t := range l.tails {
			if !closed(t) {
				deps = append(deps, t)
			}
			delete(l.tails, k)
		}
		l.global = done
		return deps, done
	}
	deps := l.after(key)
	if len(l.tails) >= pruneAt {
		for k, t := range l.tails {
			if closed(t) {
				delete(l.tails, k)
			}
		}
	}
	l.tails[key] = done
	return deps, done
}

func closed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// wait blocks until every turn in deps has ended, or stop is closed
// (stop may be nil); it reports whether every turn ended.
func wait(deps []chan struct{}, stop <-chan struct{}) bool {
	for _, d := range deps {
		select {
		case <-d:
		case <-stop:
			return false
		}
	}
	return true
}

// sessionKey names the lane of a request: params.session_id, else the
// session a session socket serves, else "" (the connection-wide lane).
// It only peeks at the params (no lookup), so a request naming its
// session by another id (approval_id, turn_id) runs on the
// connection-wide lane, ordered after everything before it.
func (ci *ConnInfo) sessionKey(params json.RawMessage) string {
	if bytes.Contains(params, []byte(`"session_id"`)) {
		var p struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(params, &p) == nil && p.SessionID != "" {
			return p.SessionID
		}
	}
	return ci.scope
}

func (ci *ConnInfo) laneState() *lanes {
	ci.lanesOnce.Do(func() { ci.lanes = newLanes() })
	return ci.lanes
}

// drainOrdered waits until every ordered request the connection has
// read is answered (the transports call it when the reader stops,
// before closing the connection, as the reader used to finish each
// ordered request before reading on).
func (ci *ConnInfo) drainOrdered() {
	if ci.lanes != nil {
		ci.lanes.wg.Wait()
	}
}

// dispatch handles one request of a streaming connection (Unix socket,
// WebSocket) on the route's lane (lanes.go), scheduled by the
// connection's lanes: ordered routes one at a time per session,
// read-only routes (LaneRead) and Concurrent routes beside them, each
// after the ordered requests of its session read before it. Nothing
// runs on the reader goroutine, so a slow request of one session never
// delays another session's requests. send queues a response; dispatch
// returns false when the connection must close.
func (s *Server) dispatch(ci *ConnInfo, req *jsonrpc.Request, send func(*jsonrpc.Response) bool) bool {
	l := ci.laneState()
	key := ci.sessionKey(req.Params)
	spec, ok := s.specs[req.Method]
	lane := LaneRead // an unknown method only gets its error answer
	if ok {
		lane = spec.Lane()
	}
	switch lane {
	case LaneConcurrent:
		timeout := spec.Timeout
		if timeout <= 0 {
			timeout = DefaultConcurrentTimeout
		}
		ci.slotsOnce.Do(func() { ci.slots = make(chan struct{}, MaxConcurrentPerConn) })
		s.dispatchAside(ci, l.after(key), ci.slots, timeout, req, send)
		return true
	case LaneRead:
		timeout := spec.Timeout
		if timeout <= 0 {
			timeout = DefaultRequestTimeout
		}
		ci.readSlotsOnce.Do(func() { ci.readSlots = make(chan struct{}, MaxReadsPerConn) })
		deps := l.after(key)
		if req.Method == methods.RuntimeHealth {
			// The liveness probe reads no session and waits for no
			// request. On a session's socket every request has the
			// session's key (ConnInfo.scope), so the probe waited behind
			// the session's turn.submit; a print run's submit is held
			// until its MCP servers have connected or failed (30 s for
			// one that never answers), the client's probe went
			// unanswered, the client took the daemon for dead and closed
			// the connection: "submit: sxh-daemon connection lost".
			deps = nil
		}
		s.dispatchAside(ci, deps, ci.readSlots, timeout, req, send)
		return true
	}
	deps, done := l.enqueue(key)
	l.inflight <- struct{}{}
	l.wg.Add(1)
	go func() {
		defer func() {
			close(done)
			<-l.inflight
			l.wg.Done()
		}()
		wait(deps, nil)
		timeout := DefaultRequestTimeout
		if ok && spec.Timeout > 0 {
			timeout = spec.Timeout // turn.submit: a turn's start
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		resp := s.Handle(withConn(ctx, ci), ci, req)
		cancel()
		if resp != nil && !send(resp) {
			ci.closeConn()
		}
	}()
	return true
}

// dispatchAside runs one request on its own goroutine once the ordered
// requests before it (deps) have ended and it holds a slot of the
// connection's pool; the answer may overtake the answers of earlier
// requests.
func (s *Server) dispatchAside(ci *ConnInfo, deps []chan struct{}, slots chan struct{}, timeout time.Duration, req *jsonrpc.Request, send func(*jsonrpc.Response) bool) {
	go func() {
		if !wait(deps, ci.ctx.Done()) {
			return
		}
		select {
		case slots <- struct{}{}:
		case <-ci.ctx.Done():
			return
		}
		defer func() { <-slots }()
		ctx, cancel := context.WithTimeout(ci.ctx, timeout)
		defer cancel()
		resp := s.Handle(withConn(ctx, ci), ci, req)
		if resp != nil && !send(resp) {
			ci.closeConn()
		}
	}()
}
