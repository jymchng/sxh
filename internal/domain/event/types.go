// Package event defines the canonical event type names of the sxh domain.
// Durable domain events are facts about completed state transitions and are
// persisted to the event store; ephemeral events are transient progress
// signals that must never be required to reconstruct durable state.
package event

import (
	"sort"
	"sync"
)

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

// ephemeral maps the known ephemeral type names. It is load-bearing: the
// kind of an envelope is derived from its type name, so an ephemeral type
// that is not registered would be routed as durable and dropped by replay
// streams. Register new ephemeral types with RegisterEphemeral.
var (
	ephemeralMu sync.RWMutex
	ephemeral   = map[string]bool{
		AgentThinking:   true,
		MessageDelta:    true,
		ToolOutput:      true,
		ProcessOutput:   true,
		AgentProgress:   true,
		WorkerHeartbeat: true,
	}
)

// RegisterEphemeral declares event type names as ephemeral (live-only,
// never persisted, Sequence 0). Call it from an init() in the package
// that declares the type constants (internal/domain/event/<area>.go),
// before the daemon starts publishing. Registering a name twice is a
// no-op.
func RegisterEphemeral(names ...string) {
	ephemeralMu.Lock()
	defer ephemeralMu.Unlock()
	for _, n := range names {
		if n != "" {
			ephemeral[n] = true
		}
	}
}

// EphemeralTypes lists the registered ephemeral type names, sorted.
func EphemeralTypes() []string {
	ephemeralMu.RLock()
	defer ephemeralMu.RUnlock()
	out := make([]string, 0, len(ephemeral))
	for n := range ephemeral {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// IsEphemeral reports whether the event type is an ephemeral signal.
func IsEphemeral(t string) bool {
	ephemeralMu.RLock()
	defer ephemeralMu.RUnlock()
	return ephemeral[t]
}

// IsDurable reports whether the event type is a durable domain event.
func IsDurable(t string) bool { return t != "" && !IsEphemeral(t) }
