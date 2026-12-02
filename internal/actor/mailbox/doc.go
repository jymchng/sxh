// Package mailbox implements the bounded, policy-controlled actor mailbox
// that sits in front of every actor of the runtime
// ([github.com/sxh-io/sxh/internal/actor/runtime]). Any goroutine may feed
// the mailbox through [Mailbox.Enqueue]; the actor's single run-loop
// goroutine drains it with [Mailbox.Dequeue].
//
// # Semantics
//
//   - Accepted messages are delivered FIFO (a single slice deque under one
//     mutex; there is no reordering anywhere in the enqueue/wait path).
//   - The capacity is fixed at construction time (forced to at least 1).
//     No unbounded internal buffering exists anywhere in this package.
//   - [Mailbox.Enqueue] is context-aware. What happens on a full mailbox
//     is selected by a [Policy]: [PolicyBlock] waits for capacity, context
//     cancellation or Close; [PolicyFail] returns [ErrFull] immediately;
//     [PolicyDrop] discards the incoming message (counted in
//     [Stats].Dropped, with an optional onDrop hook passed to [New]) and
//     reports success. Drop is meant for ephemeral traffic only because it
//     loses messages silently from the sender's point of view.
//   - [Mailbox.Close] is deterministic and idempotent: no new messages are
//     accepted, blocked producers are released with [ErrClosed], queued
//     messages remain drainable until the mailbox is empty, and blocked
//     consumers are released. [Mailbox.Dequeue] returns ok=false once the
//     mailbox is closed and drained, or when its context is cancelled.
//     Concurrent senders observe [ErrClosed] without panics.
//
// Policies are configured by name ("block", "fail", "drop") through
// [ParsePolicy], which is how configuration selects the default mailbox
// policy.
//
// # Concurrency
//
// A Mailbox is safe for concurrent use by any number of producers and
// consumers; the runtime uses exactly one consumer per actor. The onDrop
// hook runs while the mailbox lock is held, so it must be quick and must
// not call back into the mailbox.
//
// # Implementation note
//
// A bare buffered channel cannot satisfy "Close releases blocked
// producers" (a send on a closed channel panics, and a producer parked on
// a full channel is only released by a consumer). The mailbox therefore
// uses a mutex plus two condition variables over a deque. Context
// cancellation uses a transient watcher goroutine that broadcasts the
// condition; the watcher lives only as long as the blocked wait itself,
// so no per-message goroutines and no leaks are introduced.
//
// Queued values are [message.Message] from
// [github.com/sxh-io/sxh/internal/actor/message]; delivery is in-memory
// and at-most-once.
package mailbox
