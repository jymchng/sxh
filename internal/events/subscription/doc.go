// Package subscription implements the in-process pub/sub bus used for live
// event delivery. Subscriptions are session-scoped and bounded; publishers
// never block and slow subscribers lose events under an explicit drop
// policy. Ephemeral and durable events flow over the same bus and are
// distinguished by kind; cross-session leakage is impossible because
// subscriptions are keyed per session.
//
// # Types
//
//   - [Bus] is the hub. [Bus.Subscribe] registers a [Subscription] for one
//     session and a [Kind] filter; [Bus.Publish] fans an envelope out to the
//     matching subscribers of that session; [Bus.Close] tears everything
//     down. Introspection helpers: [Bus.SubscriberCount],
//     [Bus.TotalSubscribers], [Bus.Sessions] and the process-wide
//     [Bus.Dropped] counter.
//   - [Kind] selects what a subscription receives: [Durable], [Ephemeral]
//     or [All]. The filter is applied from the envelope's own class
//     ([events.Envelope.Kind]); the kind argument passed to Publish is
//     informational and is not used for filtering.
//   - [Subscription] exposes a buffered channel C (and the equivalent
//     [Subscription.Next], which also honours a context), a Done channel
//     closed on termination, [Subscription.Unsubscribe] and a per-subscriber
//     [Subscription.Dropped] counter.
//
// # Delivery rules
//
//   - Publish never blocks. If a subscriber's buffer is full the envelope
//     is dropped for that subscriber only and counted (per subscription and
//     per bus). Buffers default to [DefaultSubscriptionBuffer] (256) when
//     the requested size is not positive.
//   - Per subscriber, events arrive in publish order. Durable consumers
//     that must not lose events rely on per-session sequence numbers to
//     detect drops and recover from the durable log; see
//     [github.com/sxh-io/sxh/internal/events/replay].
//   - Subscription channels are never closed, so a consumer that lags can
//     keep draining buffered events after Unsubscribe or Close; the end of
//     the stream is signalled through Done (and [Subscription.Next] returns
//     ok=false once the buffer is empty).
//   - Publishing to a closed bus is a no-op.
//
// # Concurrency
//
// A Bus is safe for concurrent use. Publish snapshots the matching
// subscribers under a read lock and sends outside the lock, so publishers
// do not serialize on slow consumers. Unsubscribe is idempotent. The
// dispatcher ([github.com/sxh-io/sxh/internal/events/dispatcher]) publishes
// durable events here after they are committed, and the application layer
// publishes ephemeral events directly.
package subscription
