package server

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// Per-request limits of the streaming transports.
const (
	// DefaultRequestTimeout bounds an in-order request.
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
)

// dispatch handles one request of a streaming connection (Unix socket,
// WebSocket) on the route's lane (lanes.go). Ordered routes run in
// order on the caller's goroutine; read-only routes (LaneRead) and
// Concurrent routes run on their own goroutine so a slow read or a
// slow model call never stalls approvals or other requests on the
// connection. send queues a response; dispatch returns false when the
// connection must close (a response could not be queued).
func (s *Server) dispatch(ci *ConnInfo, req *jsonrpc.Request, send func(*jsonrpc.Response) bool) bool {
	if spec, ok := s.specs[req.Method]; ok {
		switch spec.Lane() {
		case LaneConcurrent:
			timeout := spec.Timeout
			if timeout <= 0 {
				timeout = DefaultConcurrentTimeout
			}
			ci.slotsOnce.Do(func() { ci.slots = make(chan struct{}, MaxConcurrentPerConn) })
			s.dispatchAside(ci, ci.slots, timeout, req, send)
			return true
		case LaneRead:
			timeout := spec.Timeout
			if timeout <= 0 {
				timeout = DefaultRequestTimeout
			}
			ci.readSlotsOnce.Do(func() { ci.readSlots = make(chan struct{}, MaxReadsPerConn) })
			s.dispatchAside(ci, ci.readSlots, timeout, req, send)
			return true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), DefaultRequestTimeout)
	resp := s.Handle(withConn(ctx, ci), ci, req)
	cancel()
	return resp == nil || send(resp)
}

// dispatchAside runs one request on its own goroutine once it holds a
// slot of the connection's pool; the answer may overtake the answers of
// earlier requests.
func (s *Server) dispatchAside(ci *ConnInfo, slots chan struct{}, timeout time.Duration, req *jsonrpc.Request, send func(*jsonrpc.Response) bool) {
	go func() {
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
