// Package dto defines the public-protocol data transfer objects. Internal
// domain structures are never exposed on the wire; adapters convert
// aggregates into these shapes (see internal/server/convert.go).
//
// The DTOs are the JSON result payloads of the methods listed in
// [github.com/sxh-io/sxh/internal/protocol/methods] and documented in
// docs/protocol.md. Field names are snake_case JSON tags; optional fields
// use omitempty (for example current_turn_id, result, error, resolved_at),
// and timestamps are RFC 3339 [time.Time] values.
//
// # Conversions
//
// Each wire type has a converter from its domain counterpart that copies
// the data and renders enum-like fields (status, state, role, item type) as
// plain strings, so adding a domain type never changes the wire shape by
// accident:
//
//   - [Session] from [FromSession] (domain/session);
//   - [Turn] from [FromTurn] (domain/turn);
//   - [Item] from [FromItem] and [FromItems] (domain/conversation);
//   - [Approval] from [FromApproval] and [FromApprovals]
//     (domain/permission);
//   - [Worker] from [FromWorker] and [FromWorkers] (domain/worker);
//   - [AttachmentInfo] from [FromAttachment] (domain/attachment);
//   - [ToolDefinition] from [FromToolDef] and [FromToolDefs]
//     (internal/tools).
//
// The single-value converters return nil for a nil input. The slice
// converters always return a non-nil slice, so empty lists encode as []
// rather than null. Config and Metadata maps are shared with the source
// aggregate, not copied: callers must pass snapshots (clones) that nobody
// is mutating, as the server does.
//
// # Events
//
// [EventFrame] is the params object of the "event" notification pushed to
// subscribers: the subscription ID, the session ID, the kind ("durable" or
// "ephemeral") and the [github.com/sxh-io/sxh/internal/events.Envelope].
// The envelope type belongs to the events package and is embedded here
// unchanged; it is part of the wire contract.
//
// # Other result shapes
//
// [Health] and [RuntimeStatus] (which embeds Health) and [Capabilities]
// describe the runtime.health, runtime.status and runtime.capabilities
// results. At the time of writing the server builds these three results as
// maps rather than with these types, and the actual capabilities result
// also carries "version" and "methods", which the [Capabilities] struct
// does not model; docs/protocol.md and the handlers in internal/server are
// authoritative for those results.
//
// The package is pure data and conversion functions with no state, so it
// is safe for concurrent use. The SDK in [github.com/sxh-io/sxh/pkg/client]
// does not import it and defines its own public types.
package dto
