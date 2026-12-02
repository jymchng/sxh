// Package conversation defines the typed conversation items that make up
// a session's history: user and assistant messages, tool calls and results,
// system messages and provider-dependent reasoning metadata. Streaming
// deltas are deliberately absent from this model: they are ephemeral
// signals (see internal/domain/event) and only completed logical messages
// become durable items.
//
// # Items
//
// An [Item] carries an identifier ("itm_..."), the owning SessionID and
// TurnID, an [ItemType], an opaque JSON Content payload, a per-session
// sequence number (Seq, assigned when the item is stored; it is zero on a
// freshly built item) and a creation time. The item types are
// [UserMessage], [AssistantMessage], [ToolCall], [ToolResult], [System]
// and [Reasoning]; provider adapters map their native structures onto
// them, and the domain does not assume all providers expose the same
// structures.
//
// # Content shapes
//
// The typed constructors fix the JSON shape of Content:
//
//   - [NewUserMessage], [NewAssistantMessage], [NewSystem]:
//     {"text": "..."};
//   - [NewToolCall]: {"call_id", "name", "arguments"};
//   - [NewToolResult]: {"call_id", "output", "is_error"};
//   - [NewReasoning]: {"summary": "..."}.
//
// [New] is the generic constructor and requires Content to be valid JSON
// but does not check the shape. [Item.Validate] checks identifiers, that
// the type is known and that Content is valid JSON. [Item.Decode]
// unmarshals Content into a caller-supplied destination.
//
// # Invariants
//
// Only completed logical messages are persisted as items (alongside a
// durable message.created event); history is append-only and ordered by
// Seq within a session. Items are plain values with no internal locking;
// they are not mutated after creation. The agent runtime
// (internal/runtime/agent) builds the provider context from these items,
// and they are exposed over the protocol as the conversation.* methods.
package conversation
