// Package event defines the canonical event type names of the sxh domain.
// Durable domain events are facts about completed state transitions and are
// persisted to the event store; ephemeral events are transient progress
// signals that must never be required to reconstruct durable state.
//
// The package holds only string constants and two classifiers. The event
// envelope, the store and the live bus live in
// [github.com/sxh-io/sxh/internal/events] and its sub-packages; this
// package exists so those layers and the domain can agree on type names
// without importing each other.
//
// # Durable event types
//
// Durable types are written to the event log in the same transaction as
// the state change they describe, with a strictly monotonic per-session
// sequence, and are replayable after restarts and disconnections. They are
// grouped by aggregate:
//
//   - session: [SessionCreated], [SessionUpdated], [SessionPaused],
//     [SessionResumed], [SessionCompleted], [SessionArchived],
//     [SessionFailed];
//   - turn: [TurnStarted], [TurnCompleted], [TurnFailed], [TurnCancelled],
//     [TurnInterrupted];
//   - conversation: [MessageCreated], [MessageUpdated];
//   - tools: [ToolExecutionStarted], [ToolExecutionCompleted],
//     [ToolExecutionFailed];
//   - permissions: [PermissionRequested], [PermissionApproved],
//     [PermissionDenied], [PermissionExpired];
//   - workers: [WorkerStarted], [WorkerStopped], [WorkerFailed],
//     [WorkerRecovered];
//   - agent: [AgentStarted], [AgentCompleted], [AgentFailed];
//   - other: [CheckpointTaken], [ArtifactStored].
//
// # Ephemeral event types
//
// [AgentThinking], [MessageDelta], [ToolOutput], [ProcessOutput],
// [AgentProgress] and [WorkerHeartbeat] are delivered only to currently
// subscribed clients, may be dropped under pressure, are never persisted
// and carry sequence number 0 on the wire.
//
// # Classification
//
// [IsEphemeral] reports whether a type is in the fixed ephemeral set;
// [IsDurable] is its complement for non-empty strings, so any unknown
// non-empty type is treated as durable. The set is read-only after
// package initialisation, so both functions are safe for concurrent use.
package event
