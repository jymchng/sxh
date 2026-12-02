// Package session defines the session aggregate: a durable coding-agent
// conversation and its execution context, together with its lifecycle
// state machine. Sessions are owned by the control plane and are fully
// independent of any client connection.
//
// # Session
//
// A [Session] has an "ses_" identifier, a Name, the WorkspacePath it
// operates in, a [Status], the CurrentTurnID (if a turn is in flight),
// string-to-string Config and Metadata maps, an optimistic-concurrency
// Version and creation/update times. [New] creates a session in
// [Created] with Version 1. [Session.Validate] requires a well-formed ID,
// a name, a workspace path and Version >= 1.
//
// Mutation of the status goes through [Session.Transition], which enforces
// the state machine, bumps Version and refreshes UpdatedAt.
// [Session.Touch] bumps Version without a state change (metadata updates).
// Repositories use Version for compare-and-set updates. [Session.Clone]
// returns a deep copy (including the maps) so that actors and
// repositories never expose internal state mutably.
// [Session.MarshalConfig] and [UnmarshalConfig] convert the Config map to
// and from its stored JSON form; UnmarshalConfig never fails and returns an
// empty map for empty or undecodable input.
//
// # State machine
//
//	CREATED     -> ACTIVE | FAILED | ARCHIVED
//	ACTIVE      -> IDLE | PAUSED | INTERRUPTED | COMPLETED | FAILED | ARCHIVED
//	IDLE        -> ACTIVE | PAUSED | COMPLETED | FAILED | ARCHIVED
//	PAUSED      -> ACTIVE | INTERRUPTED | FAILED | ARCHIVED
//	INTERRUPTED -> ACTIVE | FAILED | ARCHIVED
//	COMPLETED   -> ARCHIVED
//	FAILED      -> ARCHIVED
//	ARCHIVED    -> (none)
//
// [Archived] is the only terminal status ([Status.Terminal]);
// [Status.Running] is true for [Active] and [Idle], the states in which
// work can be submitted. [CanTransition] tests a single move and
// [TransitionsFrom] lists the successors of a status. [ParseStatus]
// converts a protocol string and rejects unknown values.
//
// # Concurrency
//
// A Session value is not safe for concurrent mutation. In the daemon each
// session is owned by its session actor (see internal/application and
// [github.com/sxh-io/sxh/internal/actor/runtime]), which serialises
// commands; other goroutines work on clones.
package session
