// Package message defines the actor messaging primitives of the sxh actor
// runtime: the [Message] interface, correlated [Request] and [Response]
// pairs used for Ask, and the [Envelope] that carries correlation
// metadata.
//
// # Delivery semantics
//
// In-memory delivery is at-most-once and FIFO per actor mailbox (see
// [github.com/sxh-io/sxh/internal/actor/mailbox]). Exactly-once effects
// require durable commands, idempotency keys and transactional state
// transitions at the application layer; the runtime never claims
// exactly-once delivery.
//
// # Request and response
//
// [NewRequest] wraps a payload [Message] with a fresh ID and a
// single-shot reply channel of capacity 1. The receiving actor answers
// with [Request.Respond] (using [OK] or [Error] to build the [Response]);
// the asker waits on [Request.Wait]. Because the channel is buffered a
// responder never blocks, and a second response, or a response arriving
// after the asker gave up, is discarded (Respond returns false). A
// [Request] itself implements [Message] (type "request:<payload type>")
// so it travels through mailboxes like any other message.
//
// Two sentinel errors complete the model, both delivered to the asker
// inside a Response: [ErrNotHandled] when a handler finished without
// responding (the runtime engine surfaces silence rather than leaving the
// asker hanging), and [ErrActorStopped] when the target actor terminated
// before responding.
//
// # Envelope and identifiers
//
// [Wrap] decorates any payload with an [Envelope] carrying a message ID,
// a correlation ID (the originating user-level operation) and a causation
// ID (the message that triggered this one). [NewID] returns a random
// 24-character hex ID from crypto/rand; these IDs are for in-memory
// correlation only and are never durable primary keys (durable IDs come
// from [github.com/sxh-io/sxh/internal/domain]).
//
// Request.Respond is safe for concurrent use; the other types are plain
// data.
package message
