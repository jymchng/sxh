// Package lifecycle defines the explicit actor lifecycle state machine
// used by the actor runtime ([github.com/sxh-io/sxh/internal/actor/runtime]).
// Transitions are validated centrally so every actor moves through the
// same observable, tested set of states.
//
// # States and transitions
//
// A [State] is one of Created, Starting, Running, Stopping, Stopped,
// Failed or Restarting. The allowed edges are fixed:
//
//	Created    -> Starting, Failed, Stopping
//	Starting   -> Running, Failed, Stopping
//	Running    -> Stopping, Failed, Restarting
//	Restarting -> Running, Failed, Stopping
//	Stopping   -> Stopped, Failed
//	Failed     -> Restarting, Stopping, Stopped
//	Stopped    -> (none)
//
// [CanTransition] answers whether a direct move is legal and
// [TransitionsFrom] lists the legal targets (returning a copy).
// [State.Terminal] reports Stopped and Failed. Failed is terminal only in
// the sense that a supervisor that chooses not to restart leaves the
// actor there; the table above still lets Failed move on to Restarting,
// Stopping or Stopped. Names render as upper-case strings ("RUNNING")
// through [State.String] and are parsed back by [ParseState]; these are
// the names the registry and runtime status report.
//
// # Observing transitions
//
// The engine reports every accepted transition as a [Transition] value
// (actor ID, from, to, reason and a UTC unix-nanosecond timestamp) to an
// optional [Observer]. The engine invokes the Observer synchronously while
// it holds the actor's internal lock, so an Observer must be fast and must
// not block or call back into the engine. The engine suppresses (and logs)
// any transition for which [CanTransition] is false.
//
// The package holds no mutable state and is safe for concurrent use.
package lifecycle
