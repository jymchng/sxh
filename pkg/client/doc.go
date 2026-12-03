// Package client is the official Go SDK for the sxh public protocol. It
// speaks the JSON-RPC 2.0 protocol documented in docs/protocol.md to a
// running sxh-daemon daemon over a Unix socket, WebSocket or HTTP, and contains
// no daemon business logic: sessions, turns, approvals and events all live
// in the daemon.
//
// # Connecting
//
// [DialUnix] (newline-delimited JSON over a Unix socket), [DialWS]
// (WebSocket, GET /ws) and [DialHTTP] (POST /rpc, verified with a
// runtime.health call) return a [*Client]. All three take [Options]:
// Token is sent as a bearer token to daemons with authentication enabled,
// and ClientID is the stable identity used for session attachments (a
// "sdk-<unix nanos>" identity is generated when empty). Unix and WebSocket
// connections are bidirectional and support live push; HTTP is
// single-shot request/response, so [Client.Subscribe] polls events.replay
// instead.
//
//	c, err := client.DialUnix(ctx, "/run/user/1000/sxh/3f9a1c2e/sxh.sock", client.Options{})
//	if err != nil {
//		return err
//	}
//	defer c.Close()
//
// # Calling methods
//
// [Client.Do] performs any protocol method with JSON-encoded params and
// decodes the result into a Go value. Typed helpers return the structs of
// types.go, typed.go, session.go and models.go: for example
// [Client.SessionCreateWith], [Client.Attach], [Client.TurnSubmitWith],
// [Client.TurnGet], [Client.ConversationHistory], [Client.EventsReplay],
// [Client.PermissionDecide], [Client.Capabilities], [Client.ModelList] and
// [Client.SessionUsage]. The older helpers [Client.Health],
// [Client.SessionCreate], [Client.SessionAttach], [Client.TurnSubmit],
// [Client.TurnCancel], [Client.Approve] and [Client.Deny] keep returning
// generic maps. [Options].RequestTimeout bounds every call whose context
// has no deadline.
//
// # Events
//
// [Client.Subscribe] starts an [EventStream] from a cursor (the last
// durable sequence the caller has already seen, 0 for everything). The
// daemon replays events after the cursor and then streams live ones.
// Durable events reach the stream in sequence order without loss or
// duplicates: duplicates are dropped, gaps are backfilled through
// events.replay, and a failed server subscription is resumed from the
// cursor. Read events with [EventStream.Next] (or the channel C), track
// progress with [EventStream.Cursor], and stop with
// [EventStream.Unsubscribe]. Ephemeral envelopes (message deltas, tool
// output) have Sequence zero and may be dropped under pressure. A stream
// that cannot continue ends with a [*StreamClosedError] naming the cursor
// to resume from. [DecodeEvent] turns an [Envelope] into its typed payload
// (for example [*TurnEvent], [*UsageRecordedEvent]).
//
// # Reconnecting
//
// [OpenSessionStream] follows one session across connection losses and
// daemon restarts when SessionStreamOptions.Reconnect is set: it redials
// with Dial (paced by [Backoff]), re-attaches with the same ClientID and
// role, resubscribes from the last delivered durable sequence and emits
// the synthetic events client.disconnected, client.reconnected and
// client.backfilled. It is opt-in; a plain [Client] never reconnects.
//
// # Errors
//
// Protocol failures are returned as [*RPCError], carrying the JSON-RPC code
// (for example not found, conflict, denied, unauthorized; see
// docs/protocol.md); use [errors.As] or [IsNotFound]. After [Client.Close]
// calls fail with [ErrClosed]; once the connection drops they fail with an
// error matching both [ErrConnectionLost] and [ErrClosed], and
// [Client.Done] is closed. Transport and decoding failures are returned
// wrapped with a "client:" prefix.
//
// # Concurrency
//
// A [Client] is safe for concurrent use: Do may be called from many
// goroutines, and responses are correlated by request ID. Each stream
// should have a single consumer. Cancelling the context passed to Do
// abandons that call only. Over HTTP the polling goroutine of a
// subscription runs until the context given to Subscribe is cancelled, so
// pass a cancellable context there.
//
// # Compatibility
//
// The SDK exposes only its own types; [Envelope] is an alias of the
// daemon's envelope type so code written against earlier versions keeps
// compiling. Decoding is tolerant: unknown result fields and unknown event
// types (area events newer than this SDK) are ignored or returned raw.
// See docs/sdk.md for a guided tour.
package client
