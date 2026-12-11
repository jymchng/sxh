// Package methods defines the public protocol method names and the
// transport-independent handler registry. All transports (unix socket,
// HTTP, WebSocket) share the same method definitions and DTOs.
//
// # Method names
//
// Every JSON-RPC method of the public protocol is a string constant,
// grouped by area:
//
//   - session: [SessionCreate], [SessionList], [SessionGet],
//     [SessionUpdate], [SessionArchive], [SessionDelete], [SessionAttach],
//     [SessionDetach];
//   - turn: [TurnSubmit], [TurnCancel], [TurnGet], [TurnList];
//   - conversation: [ConversationList], [ConversationGet],
//     [ConversationHistory];
//   - events: [EventsSubscribe], [EventsUnsubscribe], [EventsReplay],
//     [EventsLatest];
//   - permissions: [PermissionList], [PermissionGet], [PermissionApprove],
//     [PermissionDeny];
//   - workers: [WorkerList], [WorkerGet], [WorkerCancel];
//   - tools: [ToolsList], [ToolsGet];
//   - runtime: [RuntimeAuth], [RuntimeHealth], [RuntimeStatus],
//     [RuntimeShutdown], [RuntimeRestart], [RuntimeKeys], [RuntimeCapabilities],
//     [RuntimeHeapdump].
//
// [NotifyEvent] ("event") is the server-to-client notification that
// carries subscribed events (its params are
// [github.com/sxh-io/sxh/internal/protocol/dto.EventFrame]).
// [ProtocolVersion] ("1.0") is advertised by runtime.capabilities. The
// parameters and results of each method are documented in
// docs/protocol.md; this package deliberately contains no parameter types.
//
// # Registry
//
// A [Handler] takes the request context and raw JSON params and returns
// either a result value or a
// [github.com/sxh-io/sxh/internal/protocol/jsonrpc.Error]. A [Registry]
// maps method names to handlers: [New] creates an empty one,
// [Registry.Register] installs (or replaces) a handler, [Registry.Lookup]
// finds one, [Registry.Names] returns the sorted method list used for
// capability discovery, and [Registry.Dispatch] runs a request, answering
// an unknown method with a MethodNotFound error.
//
// The registry has no internal locking. The intended lifecycle is: the
// server (internal/server) builds the registry once, registering every
// handler, before it accepts connections; afterwards the registry is only
// read, which is safe from any number of goroutines. Registering
// concurrently with lookups is a data race.
//
// The registry performs no authorization, framing or transport handling:
// the server's request path checks daemon state and the caller's role
// (transport role, then attachment role) around the handler it looks up,
// and maps application errors onto the JSON-RPC error codes of
// [github.com/sxh-io/sxh/internal/protocol/jsonrpc].
//
// # Example
//
//	reg := methods.New()
//	reg.Register(methods.RuntimeHealth,
//		func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
//			return map[string]any{"status": "ok"}, nil
//		})
//	result, rpcErr := reg.Dispatch(ctx, &jsonrpc.Request{
//		JSONRPC: jsonrpc.Version,
//		Method:  methods.RuntimeHealth,
//	})
package methods
