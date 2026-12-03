package subscription

// AllSessions is the reserved subscription key of cross-session taps. No
// session has this id (session ids are "ses_<hex>").
const AllSessions = "*"

// SubscribeAll registers a live tap that receives the events of EVERY
// session (filtered by kind). It exists for daemon-internal observers and
// the global lifecycle feed (events.subscribe_all); ordinary client
// subscriptions stay keyed per session.
//
// Guarantees: events of one session arrive in the order they were
// published for that session (for durable events: sequence order, as
// published by the outbox dispatcher). No order is defined between events
// of different sessions. Like every bus subscription the tap is bounded
// and lossy: a full buffer drops the event for this tap only (Dropped
// counts them). There is no replay; consumers that need completeness
// reconcile from durable state.
func (b *Bus) SubscribeAll(kind Kind, buffer int) *Subscription {
	return b.Subscribe(AllSessions, kind, buffer)
}
