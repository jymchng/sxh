// Package dispatcher drains the transactional outbox
// ([github.com/sxh-io/sxh/internal/events/outbox]) and publishes each
// durable event to the live subscription bus
// ([github.com/sxh-io/sxh/internal/events/subscription]), marking entries
// delivered.
//
// The durable event log remains authoritative even if live delivery
// fails. Entries that cannot be delivered are retried with exponential
// backoff and jitter, and after [Config].MaxAttempts they are moved to the
// dead state, which makes terminal failure visible (it is reported through
// the outbox statistics) without ever removing the event from the log.
//
// # Usage
//
//	d := dispatcher.New(repos.Outbox, bus, dispatcher.DefaultConfig(), logger, metrics)
//	go d.Run(ctx) // once per daemon
//	...
//	d.Wake()      // after a commit that enqueued outbox rows
//
// # Concurrency and ordering
//
// [Dispatcher.Run] is the single delivery goroutine and is started once
// (a second call returns immediately). It loops: claim a batch with
// [outbox.Store].ClaimBatch (BatchSize entries), publish each envelope for
// its session with [subscription.Bus.Publish] using the kind All, then mark
// the successful ones delivered in one call and handle each failure
// individually. The loop sleeps for [Config].Interval and is cut short by
// [Dispatcher.Wake], whose non-blocking, coalescing signal lets a commit
// trigger delivery immediately. [Dispatcher.Done] is closed when Run
// returns after context cancellation. Wake, Done and Running are safe for
// concurrent use.
//
// Retry timing: after failed attempt n the delay is BackoffInitial doubled
// n-1 times, capped at BackoffMax, with jitter drawn from the upper half
// (so the actual delay is between half and the full computed value).
// Zero Config fields are replaced by the defaults of [DefaultConfig].
//
// Delivery is at-least-once (a crash between publish and MarkDelivered,
// with [outbox.Store].ResetDelivering at the next start, publishes again);
// subscribers and the replay stream discard duplicates by sequence.
// Bus publication itself cannot fail or block; the failure path exists for
// the injectable publish function and for future transports.
//
// # Metrics
//
// With a non-nil [observability.Registry] the dispatcher counts
// sxh_outbox_delivered_total, sxh_outbox_retries_total,
// sxh_outbox_dead_total and sxh_outbox_claim_failures_total.
package dispatcher
