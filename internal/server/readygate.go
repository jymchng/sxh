package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// The ready gate of the daemon's two-phase start (PERF-BOOT-11,
// docs/perf/prd-04-startup.md; docs/protocol.md "Two-phase start").
// sxh-daemon binds its sockets once the Bind phase is done
// (application.Open) and runs the Ready phase (application's Start:
// recovery, the modules' Recover, resumed turns, the queue drain) in the
// background. Until then the server answers the start-up methods
// (startupMethod) and holds every other request here: it is served once
// Ready is done, exactly as a daemon that bound its socket after Ready
// would have served it, or answered with the start-up failure.

// FeatureTwoPhaseBoot is advertised in runtime.capabilities: the daemon
// answers runtime.health (status "starting"), runtime.capabilities and
// runtime.auth before its recovery is done, and holds other requests
// until then.
const FeatureTwoPhaseBoot = "two_phase_boot"

func init() { RegisterFeatures(FeatureTwoPhaseBoot) }

// ReadyWait bounds how long a request waits for the Ready phase. It
// matches the longest wait of a client starting the daemon
// (internal/tui/daemonlink/autostart.go, startCap).
var ReadyWait = 2 * time.Minute

// readyGate holds requests until the Ready phase ends.
type readyGate struct {
	done chan struct{}
	once sync.Once
	// failure is the start-up failure (set before done closes).
	failure string
	// stopped: the daemon was stopped during the Ready phase (set
	// before done closes).
	stopped bool
	// held counts the requests waiting (tests).
	held atomic.Int32
}

// HoldUntilReady makes the server answer only the start-up methods until
// Ready or ReadyFailed is called. Call it before the first transport
// starts. A server never held serves every request at once (tests,
// embedders that start the application in one call).
func (s *Server) HoldUntilReady() {
	s.ready.Store(&readyGate{done: make(chan struct{})})
}

// Ready ends the hold: the session sockets' registry files, written when
// they were bound during the Bind phase, are brought up to date with the
// recovered state, then the held requests are served.
func (s *Server) Ready() {
	g := s.ready.Load()
	if g == nil {
		return
	}
	if s.socks != nil {
		s.socks.check()
	}
	g.once.Do(func() { close(g.done) })
}

// ReadyFailed ends the hold with the start-up failure: every held
// request, and every later one, is answered with it. why is the
// daemon's own report of the failure (what it writes to its log before
// it exits).
func (s *Server) ReadyFailed(why string) {
	g := s.ready.Load()
	if g == nil {
		return
	}
	g.once.Do(func() {
		g.failure = why
		close(g.done)
	})
}

// StoppedStarting ends the hold of a daemon stopped during its Ready
// phase (a signal): every held request, and every later one, is
// answered as any request during a stop: "daemon is shutting down".
func (s *Server) StoppedStarting() {
	g := s.ready.Load()
	if g == nil {
		return
	}
	g.once.Do(func() {
		g.stopped = true
		close(g.done)
	})
}

// startupMethod reports the requests served during the Bind phase. They
// read nothing the Ready phase changes: the daemon's own state, the
// capabilities (the modules' seams are registered in the Bind phase),
// the connection's role, and the settings files of a workspace.
func startupMethod(method string, params json.RawMessage) bool {
	switch method {
	case methods.RuntimeHealth, methods.RuntimeCapabilities, methods.RuntimeAuth:
		return true
	case methods.SettingsGet:
		// The workspace form only: a session's settings name a session,
		// whose record recovery may still change.
		var p struct {
			SessionID string `json:"session_id"`
		}
		return len(params) == 0 || json.Unmarshal(params, &p) != nil || p.SessionID == ""
	}
	return false
}

func noRelease() {}

// awaitReady holds a request until the Ready phase ends (Handle calls
// it first). It returns the context the request runs with: the time
// spent waiting does not count against the request's own time limit.
// The error is the start-up failure, a wait past ReadyWait, or a
// connection closed while waiting.
func (s *Server) awaitReady(ctx context.Context, ci *ConnInfo, req *jsonrpc.Request) (context.Context, context.CancelFunc, *jsonrpc.Error) {
	g := s.ready.Load()
	if g == nil {
		return ctx, noRelease, nil
	}
	select {
	case <-g.done:
		return ctx, noRelease, g.err()
	default:
	}
	if startupMethod(req.Method, req.Params) {
		return ctx, noRelease, nil
	}
	var gone <-chan struct{}
	if ci != nil && ci.ctx != nil {
		gone = ci.ctx.Done()
	}
	start := time.Now()
	t := time.NewTimer(ReadyWait)
	defer t.Stop()
	g.held.Add(1)
	defer g.held.Add(-1)
	select {
	case <-g.done:
	case <-gone:
		return ctx, noRelease, jsonrpc.Unavailable("the connection closed while sxh-daemon was starting")
	case <-t.C:
		return ctx, noRelease, jsonrpc.Unavailable(fmt.Sprintf("sxh-daemon is still starting (waited %s); try again", ReadyWait))
	}
	if rerr := g.err(); rerr != nil {
		return ctx, noRelease, rerr
	}
	nctx, release := extendDeadline(ctx, time.Since(start))
	return nctx, release, nil
}

// err is the answer of a request after the hold ended: nil once Ready,
// the start-up failure, or the stop's answer.
func (g *readyGate) err() *jsonrpc.Error {
	if g.stopped {
		return errShuttingDown()
	}
	if g.failure == "" {
		return nil
	}
	return jsonrpc.Unavailable("sxh-daemon exited during start-up: " + g.failure)
}

// extendDeadline is ctx with its deadline moved d later. The values are
// kept and a cancellation of ctx (its connection closed) still cancels
// it; ctx's own deadline passing does not.
func extendDeadline(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	base := context.WithoutCancel(ctx)
	var nctx context.Context
	var cancel context.CancelFunc
	if dl, ok := ctx.Deadline(); ok {
		nctx, cancel = context.WithDeadline(base, dl.Add(d))
	} else {
		nctx, cancel = context.WithCancel(base)
	}
	stop := context.AfterFunc(ctx, func() {
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cancel()
		}
	})
	return nctx, func() { stop(); cancel() }
}
