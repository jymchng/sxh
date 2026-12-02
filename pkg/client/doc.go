// Package client is the official Go SDK for the sxh public protocol. It
// speaks the JSON-RPC 2.0 protocol documented in docs/protocol.md to a
// running sxhd daemon over a Unix socket, WebSocket or HTTP, and contains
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
//	c, err := client.DialUnix(ctx, "/home/me/.local/share/sxh/sxh.sock", client.Options{})
//	if err != nil {
//		return err
//	}
//	defer c.Close()
//
// # Calling methods
//
// [Client.Do] performs any protocol method with JSON-encoded params and
// decodes the result into a Go value. The typed helpers [Client.Health],
// [Client.SessionCreate], [Client.SessionAttach], [Client.TurnSubmit],
// [Client.TurnCancel], [Client.Approve] and [Client.Deny] cover the common
// flow and return the decoded result as a generic map; use Do with your own
// struct for the rest of the protocol. A typical session lifecycle is:
// create a session, attach with a role (controller to submit turns,
// approver to resolve approvals), submit a turn, and follow the session's
// events until the turn reaches a terminal event.
//
// # Events
//
// [Client.Subscribe] starts an [EventStream] from a cursor (the last
// durable sequence the caller has already seen, 0 for everything). The
// daemon replays events after the cursor and then streams live ones
// without losing or duplicating durable events at the handoff. Read events
// with [EventStream.Next] (or the exported channel C), track progress with
// [EventStream.Cursor], and stop with [EventStream.Unsubscribe].
// Durable envelopes have strictly increasing per-session Sequence;
// ephemeral ones (message deltas, tool output) have Sequence zero and are
// best effort. If the local buffer overflows, further events are dropped
// from the stream; detect the jump in Sequence and backfill with
// [Client.Do] on events.replay from the last cursor.
//
// # Errors
//
// Protocol failures are returned as [*RPCError], carrying the JSON-RPC code
// (for example not found, conflict, denied, unauthorized; see
// docs/protocol.md); use [errors.As] or [IsNotFound]. After [Client.Close],
// or once the connection drops, calls fail with [ErrClosed]. Transport and
// decoding failures are returned wrapped with a "client:" prefix.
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
// The client does not interpret the typed DTOs of the protocol; helper
// results are plain maps, and [EventStream] yields the daemon's event
// envelope (id, type, version, session_id, sequence, occurred_at,
// correlation, causation, payload).
package client
