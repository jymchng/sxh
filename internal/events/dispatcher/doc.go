// Package dispatcher delivers committed durable events from the
// transactional outbox ([github.com/sxh-io/sxh/internal/events/outbox])
// to the live subscription bus
// ([github.com/sxh-io/sxh/internal/events/subscription]), one lane per
// session, and marks the entries delivered.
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
//	go d.Run(ctx)                 // once per daemon
//	...
//	d.Handoff(sessionID, envs)    // after a commit, with its envelopes
//	d.WakeSession(sessionID)      // after appending rows outside Handoff
//	d.Wake()                      // same, session unknown
//
// # Lanes (EVT-LANE-1)
//
// Every session with events in flight has a lane: an in-memory queue of
// envelopes handed over at commit, sorted by sequence, and a cursor (the
// last sequence published). A lane publishes strictly in sequence order.
// When the next envelope is not cursor+1 (a concurrent commit's hand-off
// is still on its way, or rows were appended outside Handoff), or when
// the lane is new, it reads its session's pending entries with
// [outbox.Store].Pending (a read, no claim) to fill the gap. A periodic
// discovery pass ([Config].Interval, or at once after Wake) asks
// [outbox.Store].PendingSessions which sessions have due entries beyond
// what their lanes know: crash recovery, retries due after a restart,
// appends made outside Handoff.
//
// [Config].Workers goroutines step ready lanes from one FIFO queue. A
// step delivers at most [Config].BatchSize entries; a lane with more
// work goes back to the tail, so sessions are served round-robin. A lane
// is in the queue (or running) at most once, so a flooding session
// occupies at most one worker and another session's hand-off is
// published within microseconds of its commit. The lanes map and each
// lane have their own short mutexes; nothing on the delivery path waits
// for the database.
//
// Delivered entries are marked in the outbox by a separate marker
// goroutine, in one transaction every [Config].MarkInterval. Delivery is
// at-least-once: a crash before the mark publishes the entries again at
// the next start, and subscribers and the replay stream discard
// duplicates by sequence.
//
// # Failures and order
//
// A failed publish records the attempt with [outbox.Store].MarkFailed and
// blocks the lane until the retry time: the session's later entries wait
// (per-session order), other sessions are unaffected. Retry timing:
// after failed attempt n the delay is BackoffInitial doubled n-1 times,
// capped at BackoffMax, with jitter drawn from the upper half. After
// MaxAttempts the entry is dead-lettered ([outbox.Store].MarkDead) and the
// lane moves on. Bus publication itself cannot fail or block; the failure
// path exists for the injectable publish function and future transports.
// Zero Config fields are replaced by the defaults of [DefaultConfig].
//
// [Dispatcher.Run] starts the workers, the marker and the discovery loop
// (a second call returns immediately); [Dispatcher.Done] is closed when
// Run returns after context cancellation, after a final mark round.
// Handoff, Wake, WakeSession, Done and Running are safe for concurrent
// use.
//
// # Metrics
//
// With a non-nil [observability.Registry] the dispatcher counts
// sxh_outbox_delivered_total, sxh_outbox_retries_total,
// sxh_outbox_dead_total and sxh_outbox_claim_failures_total (outbox read
// failures).
package dispatcher
