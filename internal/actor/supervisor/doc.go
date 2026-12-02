// Package supervisor provides the supervision decision logic for one-for-one
// restart policies: a restart budget counted over a sliding window and an
// exponential backoff, plus a [Tracker] that keeps an auditable failure
// history per supervised actor.
//
// # Pieces
//
//   - [Policy] holds MaxRestarts within Window and the backoff bounds.
//     [Policy.Decide] returns [Restart] while fewer than MaxRestarts
//     restarts were recorded inside the window, otherwise [Stop].
//     [Policy.Backoff] gives the delay for failure number n (1-based),
//     doubling from BackoffInitial up to BackoffMax.
//   - [Tracker] applies a Policy to many actors. [Tracker.RecordFailure]
//     trims the actor's history to the window, remembers the failure as a
//     [FailureRecord], and either appends the failure to the restart
//     history (returning [Restart]) or returns [Stop] when the budget is
//     exhausted. [Tracker.History] and [Tracker.LastFailure] expose copies
//     of the state.
//
// A Tracker is safe for concurrent use and only holds a mutex for the
// duration of each call.
//
// # Relationship to the runtime
//
// The pure decision rules are kept separate so they stay independently
// testable. As the code stands,
// [github.com/sxh-io/sxh/internal/actor/runtime] does not import this
// package: the engine implements the same budget and backoff rules inline
// (with its own Supervision type and the additional stop and escalate
// failure actions). This package is therefore a reference implementation
// of the rules rather than a dependency of the engine.
package supervisor
