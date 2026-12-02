// Package replay implements the race-free replay-to-live handoff: a
// [Stream] of durable session events that starts at a client cursor,
// replays history from the durable log and then continues seamlessly with
// live events. It is the engine behind the events.subscribe protocol
// method (see docs/protocol.md) and is used through the application
// layer's session service.
//
// # The handoff sequence
//
// [NewLiveStream] performs the normative steps in this order:
//
//  1. register a durable-only live subscription on the
//     [subscription.Bus];
//  2. capture the durable high-water mark with [store.Store].Latest;
//  3. replay the events after the client's cursor, trimmed to the
//     high-water mark, with [store.Store].Replay;
//  4. deliver live durable events beyond the mark from the subscription.
//
// Because the subscription is registered before the high-water mark is
// read, every event committed after the read is already flowing into the
// subscription buffer, and every event committed before the read is in the
// replay set. Duplicates across the two phases are eliminated by tracking
// the last emitted sequence, so the subscriber never misses an event and
// never sees one twice.
//
// # Using a stream
//
//	st, err := replay.NewLiveStream(ctx, eventStore, bus, sessionID, cursor, 0)
//	if err != nil { ... }
//	defer st.Close()
//	for {
//		env, err := st.Next(ctx)
//		if gap, ok := replay.IsGap(err); ok {
//			// env is valid, but events gap.Expected..gap.Got-1 were
//			// missed (live buffer overflow); backfill with Replay.
//		} else if err != nil {
//			return err // context cancelled or stream closed
//		}
//		handle(env)
//	}
//
// # Gaps and errors
//
// If the subscriber buffer overflows (the bus drops events for slow
// subscribers rather than blocking publishers) the discontinuity is
// detectable: when the next live event has a sequence beyond the expected
// one, [Stream.Next] returns that event together with an [ErrGap]
// carrying the expected and observed sequences. The stream then continues
// from the observed sequence, so a caller may backfill the gap from the
// store (for example with events.replay) and keep streaming, or reconnect
// with [Stream.Cursor]. Use [IsGap] to test an error. Next also returns
// the context error on cancellation and a plain error when the
// subscription has been closed.
//
// Only durable events flow through a Stream; ephemeral events ride a
// separate subscription and may interleave in clients (distinguishable by
// kind and sequence 0).
//
// # Concurrency
//
// A Stream has a single consumer: Next, Cursor, ExpectedNext and Close
// must not be called concurrently with each other. Close is idempotent
// when called from the consumer goroutine and releases the underlying
// subscription; always call it (also on error paths) to avoid leaking the
// subscription.
package replay
