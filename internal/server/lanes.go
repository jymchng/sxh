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

// concurrentReads are the read-only routes that run on the read lane:
// the nine the TUI waits on (PERF-WIRE-01) and every other route an
// audit found to only read (PERF-WIRE-10; docs/perf/results/phase1-wire.md
// lists the routes kept ordered and why). Each handler was audited: it changes no
// session state (at most a cache that other connections already share
// concurrently), it is safe to run beside the same connection's
// ordered requests, and no client call site depends on it being
// answered before a later request of the same connection. Some of these
// routes are declared outside internal/server (model.list in
// internal/usage, commands.list in internal/extensions/module), so the
// lane is set here when the routes are assembled.
var concurrentReads = map[string]bool{
	"agent.definitions.list":            true,
	"artifact.get":                      true,
	"client.prefs.get":                  true,
	"commands.list":                     true,
	"conversation.get":                  true,
	"conversation.history":              true,
	"conversation.list":                 true,
	"design.project.list":               true,
	"events.latest":                     true,
	"events.replay":                     true,
	"instructions.list":                 true,
	"interaction.get":                   true,
	"interaction.list":                  true,
	"mcp.tasks":                         true,
	"memory.get":                        true,
	"memory.list":                       true,
	"model.list":                        true,
	"mods.list":                         true,
	"monitor.get":                       true,
	"monitor.list":                      true,
	"output_style.list":                 true,
	"page.comment.list":                 true,
	"page.get":                          true,
	"page.list":                         true,
	"permission.auto_mode.rules":        true,
	"permission.auto_mode.setup.status": true,
	"permission.blocked.list":           true,
	"permission.get":                    true,
	"permission.list":                   true,
	"permission.rules.list":             true,
	"plugin.marketplace.list":           true,
	"process.get":                       true,
	"process.list":                      true,
	"process.logs":                      true,
	"profiles.get":                      true,
	"profiles.list":                     true,
	"runtime.capabilities":              true,
	"runtime.health":                    true,
	"runtime.keys":                      true,
	"runtime.status":                    true,
	"runtime.usage":                     true,
	"sandbox.status":                    true,
	"schedule.get":                      true,
	"schedule.list":                     true,
	"session.changes":                   true,
	"session.checkpoints":               true,
	"session.code_mode.scripts":         true,
	"session.context":                   true,
	"session.export":                    true,
	"session.get":                       true,
	"session.goal.get":                  true,
	"session.list":                      true,
	"session.overview":                  true,
	"session.peers":                     true,
	"session.snapshot":                  true,
	"session.todos":                     true,
	"session.tree":                      true,
	"session.usage":                     true,
	"settings.get":                      true,
	"shell.status":                      true,
	"team.get":                          true,
	"tool.output_tail":                  true,
	"tools.get":                         true,
	"turn.get":                          true,
	"turn.list":                         true,
	"turn.queue.list":                   true,
	"worker.get":                        true,
	"worker.list":                       true,
	"workflow.get":                      true,
	"workflow.list":                     true,
	"workflow.named":                    true,
	"workspace.files":                   true,
	"workspace.roots":                   true,
	"workspace.imports.get":             true,
	"workspace.trust.get":               true,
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
