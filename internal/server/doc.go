// Package server exposes the sxh public protocol (JSON-RPC 2.0) over three
// transports: a Unix domain socket, HTTP and WebSocket. All transports share
// one method registry and one set of DTOs, so the protocol is transport
// independent. Clients are attachments, never owners: a disconnect never
// terminates a session or an execution.
//
// The package is the outermost layer of the daemon. It authenticates
// connections, authorizes each request, decodes parameters, calls
// [github.com/sxh-io/sxh/internal/application.Services] and encodes the
// result with the versioned DTOs of
// [github.com/sxh-io/sxh/internal/protocol/dto]. Method names and framing
// come from [github.com/sxh-io/sxh/internal/protocol/methods] and
// [github.com/sxh-io/sxh/internal/protocol/jsonrpc]. The wire format is
// specified in docs/protocol.md.
//
// # Key types
//
//   - [Server] is the transport-independent core, built by [New]. Its
//     Handle method executes one request for one connection and returns the
//     response (nil for a notification).
//   - [UnixTransport] ([NewUnixTransport]) serves newline-delimited
//     JSON-RPC frames in both directions; server pushes (method "event")
//     use the same framing.
//   - [HTTPTransport] ([NewHTTPTransport]) serves POST /rpc (one request and
//     one response per exchange), GET /ws (WebSocket text frames), GET
//     /healthz, GET /metrics (Prometheus text) and a JSON index at /. It
//     is off by default; every request passes a security gate first (see
//     "HTTP transport security" below).
//   - [ConnInfo] is the per-connection context: client identity, transport
//     name, transport role, the bounded outbound queue and the live
//     subscriptions. It has its own lifetime context, so subscription pumps
//     outlive individual requests and end exactly when the connection ends.
//   - [Hub] tracks live connections per client ID.
//   - [Authorizer] maps bearer tokens (config auth.tokens) to roles.
//
// # Authentication and authorization
//
// Two independent layers apply to every request.
//
// Transport role. With no tokens configured the [Authorizer] is disabled
// and every Unix-socket connection is trusted as admin (local default).
// With tokens configured, an anonymous Unix-socket connection is an
// observer and upgrades through the runtime.auth method; an upgrade never
// lowers a role. The Unix transport has no handshake token and relies on
// runtime.auth.
//
// HTTP transport security. HTTP and WebSocket requests are never
// anonymous. Before any handler runs, the gate checks the Host header
// (loopback, the listen address or http.allowed_hosts), refuses every
// Origin that is not in http.allowed_origins, and requires a bearer token
// (401 otherwise): a token of auth.tokens with its role, or, when none
// are configured, the token the daemon generates in <data_dir>/http.token
// (admin). Tokens come from the Authorization: Bearer header or, on the
// WebSocket endpoint, a "token" query parameter. POST /rpc requires
// Content-Type: application/json (415). http.insecure_no_auth turns the
// token off on a loopback listener only. A non-loopback listener needs
// auth.tokens. See docs/protocol/transport.md.
//
// Attachment role. Roles are ordered observer < controller < approver <
// admin. runtime.auth, session.attach and session.detach manage identity
// themselves and skip the attachment check; runtime.shutdown requires an
// admin transport role. For every other method the minimum attachment role
// is: controller for turn.submit, turn.cancel and session.update; approver
// for permission.approve and permission.deny; admin for session.archive and
// session.delete; observer (no attachment needed) for everything else.
// Mutations are checked against the connection's client ID: a client that
// is not attached gets "unauthorized", an attached client with too low a
// role gets "denied". permission.approve and permission.deny carry no
// session ID, so the session is resolved through the approval record first,
// which means an approval cannot be resolved through the wrong session. The
// approval decision is recorded under the connection's client ID ("approver"
// over HTTP, where the request context carries no connection).
//
// session.attach additionally applies role dominance: a client can attach
// with a role no higher than its transport role unless the transport role is
// admin. The connection adopts the explicit client_id of its first
// session.attach; a later attach with a different ID on the same connection
// is rejected with "conflict".
//
// # Errors
//
// Application errors are mapped by their kind: not found, conflict, timeout
// (context deadline exceeded) and internal. When the daemon is shutting down
// every request is answered with "unavailable". Malformed frames yield the
// JSON-RPC parse and invalid-request errors with a null ID.
//
// # Events and subscriptions
//
// events.replay returns durable envelopes after a cursor. events.subscribe
// on a streaming transport (Unix socket, WebSocket) starts two pumps on the
// connection context: a durable pump fed by a race-free replay-to-live
// stream ([github.com/sxh-io/sxh/internal/events/replay]) and an ephemeral
// pump fed by the live bus. Both push "event" notifications tagged with the
// subscription ID and kind; the two channels may interleave and are told
// apart by kind and by sequence 0 for ephemeral frames. Durable ordering is
// per session.
//
// Each connection has a bounded outbound queue (256 frames for the Unix and
// WebSocket transports). When it is full, ephemeral frames are dropped and
// counted; a durable frame that cannot be queued closes the connection, so
// that the client reconnects and replays from its cursor instead of losing
// a durable event silently. Responses are queued as durable frames.
//
// HTTP carries no connection state: the request context holds no
// [ConnInfo], so events.subscribe returns the current page of events and a
// cursor for polling instead of a live stream, and events.unsubscribe is
// rejected. HTTP clients identify themselves with the X-Sxh-Client header,
// or get a generated ID per request. For the same reason the transport role
// seen by session.attach is observer on HTTP, so over HTTP only observer
// attachments can be created.
//
// # Concurrency
//
// Each Unix or WebSocket connection runs a reader loop (decode, handle,
// encode) and one writer goroutine that drains the outbound queue, so
// requests on one connection are handled sequentially while notifications
// are pushed concurrently. Each request runs under a 30 second timeout on a
// context derived from the connection, not from the transport. HTTP handles
// each request on the net/http goroutine. Inbound messages are limited to 1
// MiB. WebSocket connections use a 60 second read deadline renewed by pongs
// and a 25 second ping interval. [Server], [Hub] and [ConnInfo] are safe
// for concurrent use; [Server.Close] closes every connection and the
// transports' Stop methods drain their listeners.
//
// # Usage
//
//	srv := server.New(app, cfg)
//	unix := server.NewUnixTransport(srv, cfg.Socket.Path)
//	if err := unix.Start(); err != nil { ... }
//	defer unix.Stop(ctx)
//
//	if cfg.HTTP.Enabled {
//		h, err := server.NewHTTPTransport(srv, cfg.HTTP.Listen)
//		if err != nil { ... }
//		if err := h.Start(); err != nil { ... }
//		defer h.Stop(ctx)
//	}
//
// The client side of the same protocol is the public SDK
// [github.com/sxh-io/sxh/pkg/client].
package server
