package server

import "sort"

// Lane says how a streaming connection (Unix socket, WebSocket) runs a
// route (PERF-WIRE-01, PERF-GUARD-05; docs/perf/prd-02-wire.md).
type Lane uint8

const (
	// LaneOrdered runs the request on the connection's reader, in the
	// order the requests arrived: the next request is not read before
	// this one has its answer. Every mutating route is ordered.
	LaneOrdered Lane = iota
	// LaneRead runs a read-only request on its own goroutine (at most
	// MaxReadsPerConn at once per connection), so a slow read never
	// delays the requests behind it. A read that arrives after an
	// ordered request still starts after that request has its answer
	// (the reader is blocked meanwhile), so read-after-write on one
	// connection is unchanged; its answer may overtake earlier
	// requests' answers (JSON-RPC ids match them).
	LaneRead
	// LaneConcurrent runs a long call (model calls, shell commands) on
	// its own goroutine, bounded by MaxConcurrentPerConn
	// (RouteSpec.Concurrent).
	LaneConcurrent
)

// String names the lane (tests, logs).
func (l Lane) String() string {
	switch l {
	case LaneRead:
		return "read"
	case LaneConcurrent:
		return "concurrent"
	default:
		return "ordered"
	}
}

// concurrentReads are the read-only routes the TUI waits on that run on
// the read lane (PERF-WIRE-01). Each handler was audited: it changes no
// session state (at most a cache that other connections already share
// concurrently), it is safe to run beside the same connection's
// ordered requests, and no client call site depends on it being
// answered before a later request of the same connection. Some of these
// routes are declared outside internal/server (model.list in
// internal/usage, commands.list in internal/extensions/module), so the
// lane is set here when the routes are assembled.
var concurrentReads = map[string]bool{
	"session.context":      true,
	"settings.get":         true,
	"conversation.history": true,
	"conversation.list":    true,
	"session.overview":     true,
	"commands.list":        true,
	"model.list":           true,
	"workspace.files":      true,
	"runtime.health":       true,
}

// Lane reports how dispatch runs the route on a streaming connection.
func (spec RouteSpec) Lane() Lane {
	switch {
	case spec.Concurrent:
		return LaneConcurrent
	case spec.ReadOnly:
		return LaneRead
	default:
		return LaneOrdered
	}
}

// Methods lists every registered method, sorted (lane and contract
// tests).
func (s *Server) Methods() []string {
	out := make([]string, 0, len(s.specs))
	for m := range s.specs {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}
