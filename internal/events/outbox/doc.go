// Package outbox defines the delivery side of the transactional outbox
// that moves committed durable events to live subscribers.
//
// A durable state transition and its outbox entry commit in the same
// database transaction (the SQLite implementation in
// [github.com/sxh-io/sxh/internal/storage/sqlite] owns that path), so an
// event can never be committed without being scheduled for delivery. This
// package only describes how entries are consumed; the consumer is
// [github.com/sxh-io/sxh/internal/events/dispatcher].
//
// # Entry life cycle
//
// An entry carries a [Status]:
//
//	pending -> delivering -> delivered
//	   ^            |
//	   |            +--> pending (MarkFailed, retried at nextAttempt)
//	   |            +--> dead    (MarkDead, retry cycle ended)
//	   +-- ResetDelivering (crash recovery)
//
// [Store.ClaimBatch] atomically moves up to limit pending, due entries to
// delivering and returns them as [Delivery] values pairing the outbox ID,
// the attempt count (already including the current attempt) and the full
// [events.Envelope]. The dispatcher then calls [Store.MarkDelivered],
// [Store.MarkFailed] (schedule a retry, record the error) or
// [Store.MarkDead]. A crash between claim and delivery leaves entries in
// delivering; [Store.ResetDelivering] returns them to pending at daemon
// startup. [Store.Stats] reports the backlog as [Stats].
//
// # Guarantees
//
// Delivery from the outbox is at-least-once: an entry can be delivered
// again after a crash or a failed MarkDelivered, so consumers de-duplicate
// by the envelope's per-session sequence (the replay stream does). The
// event log stays authoritative whatever happens to outbox entries; a
// dead entry never removes its event from the log.
package outbox
