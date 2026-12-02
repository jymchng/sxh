// Package event defines the canonical event type names of the sxh domain.
// Durable domain events are facts about completed state transitions and are
// persisted to the event store; ephemeral events are transient progress
// signals that must never be required to reconstruct durable state.
package event

// Durable domain events. These are recorded in the durable event log and
// replayable after restarts and disconnections.
const (
	SessionCreated   = "session.created"
	SessionUpdated   = "session.updated"
	SessionPaused    = "session.paused"
	SessionResumed   = "session.resumed"
	SessionCompleted = "session.completed"
	SessionArchived  = "session.archived"
	SessionFailed    = "session.failed"

	TurnStarted     = "turn.started"
	TurnCompleted   = "turn.completed"
	TurnFailed      = "turn.failed"
	TurnCancelled   = "turn.cancelled"
	TurnInterrupted = "turn.interrupted"

	MessageCreated = "message.created"
	MessageUpdated = "message.updated"

	ToolExecutionStarted   = "tool.execution.started"
	ToolExecutionCompleted = "tool.execution.completed"
	ToolExecutionFailed    = "tool.execution.failed"

	PermissionRequested = "permission.requested"
	PermissionApproved  = "permission.approved"
	PermissionDenied    = "permission.denied"
	PermissionExpired   = "permission.expired"

	WorkerStarted   = "worker.started"
	WorkerStopped   = "worker.stopped"
	WorkerFailed    = "worker.failed"
	WorkerRecovered = "worker.recovered"

	AgentStarted   = "agent.started"
	AgentCompleted = "agent.completed"
	AgentFailed    = "agent.failed"

	CheckpointTaken = "checkpoint.taken"

	ArtifactStored = "artifact.stored"
)

// Ephemeral events. These are live progress signals delivered only to
// currently subscribed clients; they are never persisted and never
// required to reconstruct authoritative state.
const (
	AgentThinking   = "agent.thinking"
	MessageDelta    = "message.delta"
	ToolOutput      = "tool.output"
	ProcessOutput   = "process.output"
	AgentProgress   = "agent.progress"
	WorkerHeartbeat = "worker.heartbeat"
)

// ephemeral maps the known ephemeral type names.
var ephemeral = map[string]bool{
	AgentThinking:   true,
	MessageDelta:    true,
	ToolOutput:      true,
	ProcessOutput:   true,
	AgentProgress:   true,
	WorkerHeartbeat: true,
}

// IsEphemeral reports whether the event type is an ephemeral signal.
func IsEphemeral(t string) bool { return ephemeral[t] }

// IsDurable reports whether the event type is a durable domain event.
func IsDurable(t string) bool { return t != "" && !ephemeral[t] }
