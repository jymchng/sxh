// Package registry tracks the live actor records of one actor engine:
// identity, kind, lifecycle state and supervision statistics. It backs the
// engine's duplicate-ID prevention and the actor listing used for runtime
// diagnostics.
//
// A [Record] is a plain value describing one actor (ID, Kind, current
// [lifecycle.State], RestartCount, LastError, StartedAt, LastRestart and
// StoppedAt). The [Registry] stores records by ID:
//
//   - [Registry.Register] inserts a record in state Created and fails with
//     [ErrDuplicate] if the ID is already present, including as the record
//     of a terminated actor that has not been removed;
//   - [Registry.Lookup] and [Registry.List] return copies (List is sorted
//     by ID), so callers can never mutate registry state through them;
//   - [Registry.Update] applies a read-modify-write function under the
//     registry lock (the ID cannot be changed, and returning the zero
//     Record leaves the entry untouched); [Registry.SetState] is the
//     helper used for lifecycle changes and stamps StoppedAt when the new
//     state is terminal;
//   - [Registry.Remove] deletes a record and [Registry.Size] counts them.
//     Unknown IDs yield [ErrNotFound] from Lookup and Update.
//
// The runtime engine ([github.com/sxh-io/sxh/internal/actor/runtime])
// registers an actor on Spawn, updates the record from its lifecycle
// transitions and supervision code, and removes the record when the actor
// stops gracefully (state Stopped). The record of an actor that ended in
// state Failed is retained for diagnostics, so that ID cannot be spawned
// again on the same engine until the record is removed.
//
// A Registry is safe for concurrent use (a RWMutex guards the map).
package registry
