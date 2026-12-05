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
//	pending --> delivered        (MarkDelivered)
//	   |  ^
//	   |  +-- MarkFailed (retry at nextAttempt, attempts recorded)
//	   +----> dead               (MarkDead, retry cycle ended)
//
// Nothing is claimed: [Store.Pending] reads up to limit pending entries of
// one session after a sequence, in sequence order, as [Delivery] values
// (outbox ID, failed attempts so far, earliest next attempt and the full
// [events.Envelope]); [Store.PendingSessions] lists the sessions with due
// entries for discovery. The single in-process dispatcher keeps a cursor
// per session, so an entry is not published twice by one daemon; after a
// crash, entries published but not yet marked are published again.
// Entries are marked by event ID. The legacy delivering state (written by
// daemons before per-session lanes) is returned to pending by
// [Store.ResetDelivering] at startup. [Store.Stats] reports the backlog
// as [Stats].
//
// # Guarantees
//
// Delivery from the outbox is at-least-once: an entry can be delivered
// again after a crash or a failed MarkDelivered, so consumers de-duplicate
// by the envelope's per-session sequence (the replay stream does). The
// event log stays authoritative whatever happens to outbox entries; a
// dead entry never removes its event from the log.
package outbox
