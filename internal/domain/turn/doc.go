// Package turn defines the turn aggregate: one user request plus the
// complete execution that results from it, governed by an explicit
// lifecycle state machine. Turns belong to exactly one session.
//
// # Turn
//
// A [Turn] has a "trn_" identifier, its SessionID, the user Input, a
// [Status], the final Result or Error text, the ExecutionID of the worker
// execution handling it, StartedAt/CompletedAt timestamps, creation and
// update times and a Metadata map. [New] creates a [Pending] turn.
// [Turn.Validate] requires well-formed IDs and a non-blank Input.
//
// # State machine
//
//	PENDING              -> RUNNING | FAILED | CANCELLED
//	RUNNING              -> WAITING_FOR_APPROVAL | COMPLETED | FAILED | CANCELLED | INTERRUPTED
//	WAITING_FOR_APPROVAL -> RUNNING | FAILED | CANCELLED
//	INTERRUPTED          -> RUNNING | FAILED | CANCELLED
//	COMPLETED, FAILED, CANCELLED -> (none)
//
// [Turn.Transition] enforces the table and maintains the timestamps:
// StartedAt is set the first time the turn enters [Running], and
// CompletedAt whenever it enters a terminal status. [Status.Terminal] is
// true for [Completed], [Failed] and [Cancelled] only. [Interrupted] is
// not terminal in the table (it can move back to RUNNING).
// Startup recovery and graceful shutdown mark a turn that was RUNNING as
// INTERRUPTED rather than re-running it; the table has no PENDING ->
// INTERRUPTED edge, so recovery cannot interrupt a PENDING turn.
// [CanTransition] and [TransitionsFrom] expose the table; [ParseStatus]
// converts a protocol string.
//
// A turn that is waiting for approval moves to
// [WaitingForApproval] while a durable permission request (see
// [github.com/sxh-io/sxh/internal/domain/permission]) is pending, and back
// to [Running] once it is resolved.
//
// A Turn is a plain struct with no locking: the session actor serialises
// lifecycle transitions and repositories persist them inside the same
// transaction as the corresponding durable event.
package turn
