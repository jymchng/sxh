// Package events provides the sxh event-system building blocks: the event
// [Envelope], the [NewEvent] pre-persistence form, the [Kind]
// classification, and the [Publisher] contract. The surrounding
// sub-packages implement the rest of the pipeline.
//
// # Event classes
//
// Events communicate and record facts. There are two classes, told apart
// by their type name (the canonical names live in
// [github.com/sxh-io/sxh/internal/domain/event]) and reported by
// [Envelope.Kind]:
//
//   - Durable domain events ([KindDurable]) are the authoritative record of
//     state transitions. They are appended to the SQLite event log inside
//     the same transaction as the state change they describe, carry a
//     strictly monotonic per-session Sequence, and can be replayed after
//     restarts and disconnections.
//   - Ephemeral events ([KindEphemeral], e.g. message.delta, tool.output)
//     are live progress signals. They are published in process only, never
//     persisted, never required to reconstruct state, carry Sequence 0,
//     may be dropped under pressure and never block publishers.
//
// # The pipeline and its packages
//
//	state change + event rows (one SQLite transaction, internal/storage/sqlite)
//	        |
//	        v   Handoff (per session) / Wake
//	outbox.Store -- Pending -----> dispatcher.Dispatcher (one lane per session)
//	                                      |  Publish
//	                                      v
//	                              subscription.Bus  --> live subscribers
//	                                      ^
//	          store.Store (Replay/Latest) + bus --> replay.Stream
//
// The sub-packages are:
//
//   - [github.com/sxh-io/sxh/internal/events/store] is the read side of
//     the durable log (Replay and Latest).
//   - [github.com/sxh-io/sxh/internal/events/outbox] is the delivery side
//     of the transactional outbox (read pending, mark delivered, retry,
//     dead).
//   - [github.com/sxh-io/sxh/internal/events/dispatcher] delivers each
//     session's committed events in its own lane and publishes them to
//     the bus, with retries and dead-lettering.
//   - [github.com/sxh-io/sxh/internal/events/subscription] is the
//     in-process, session-scoped, bounded pub/sub bus.
//   - [github.com/sxh-io/sxh/internal/events/replay] combines the store and
//     the bus into the race-free replay-to-live stream used by
//     events.subscribe.
//
// The SQLite implementation of the store and outbox contracts, including
// sequence allocation, lives in [github.com/sxh-io/sxh/internal/storage/sqlite];
// the application layer's EventService
// ([github.com/sxh-io/sxh/internal/application]) commits events with state
// changes and publishes ephemeral events directly on the bus.
//
// # Guarantees
//
//   - Durable per-session ordering: sequences are strictly increasing per
//     session. There is no global ordering across sessions.
//   - Durable events are persisted before they are acknowledged or
//     delivered live; live delivery is a best-effort projection of the log,
//     and a client that misses frames recovers by replaying from its last
//     cursor.
//   - Replay-to-live handoff registers the live subscription before the
//     high-water mark is captured, so no committed event is lost; clients
//     can detect any gap from sequence numbers.
//
// This package contains only types and an interface; it holds no state and
// is safe for concurrent use.
package events
