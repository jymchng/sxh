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
)

// dispatch handles one request of a streaming connection (Unix socket,
// WebSocket). Ordinary routes run in order on the caller's goroutine;
// Concurrent routes run on their own goroutine so a slow model call
// never stalls approvals or other requests on the connection. send
// queues a response; dispatch returns false when the connection must
// close (a response could not be queued).
func (s *Server) dispatch(ci *ConnInfo, req *jsonrpc.Request, send func(*jsonrpc.Response) bool) bool {
	if spec, ok := s.specs[req.Method]; ok && spec.Concurrent {
		timeout := spec.Timeout
		if timeout <= 0 {
			timeout = DefaultConcurrentTimeout
		}
		ci.slotsOnce.Do(func() { ci.slots = make(chan struct{}, MaxConcurrentPerConn) })
		go func() {
			select {
			case ci.slots <- struct{}{}:
			case <-ci.ctx.Done():
				return
			}
			defer func() { <-ci.slots }()
			ctx, cancel := context.WithTimeout(ci.ctx, timeout)
			defer cancel()
			resp := s.Handle(withConn(ctx, ci), ci, req)
			if resp != nil && !send(resp) {
				ci.closeConn()
			}
		}()
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), DefaultRequestTimeout)
	resp := s.Handle(withConn(ctx, ci), ci, req)
	cancel()
	return resp == nil || send(resp)
}
