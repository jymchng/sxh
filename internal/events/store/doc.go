// Package store defines the read side of the durable event log, the
// contract that replay and subscription code consume. The SQLite
// implementation lives in [github.com/sxh-io/sxh/internal/storage/sqlite];
// sequence allocation and the transactional append of events together with
// their outbox entries belong to that implementation, not to this package.
//
// A [Store] offers two operations over the per-session log of
// [events.Envelope] values:
//
//   - Replay returns the events of one session with sequence greater than
//     afterSeq, ordered by sequence, optionally restricted to a set of event
//     types; a limit of zero or less means unlimited.
//   - Latest returns the current high-water mark (the highest durable
//     sequence) and whether any durable event exists for the session.
//
// Only durable events are ever stored, so a Store never returns ephemeral
// envelopes. Replay results are a stable, ordered prefix of the log:
// callers resume by passing the last sequence they processed as afterSeq.
// [github.com/sxh-io/sxh/internal/events/replay] builds on both operations
// to hand over from replay to live delivery, and the events.replay protocol
// method serves clients directly from Replay.
//
// Implementations must be safe for concurrent use.
package store
