package client

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/events"
)

// Public protocol types. Everything a client needs to name is declared
// in this package; the daemon's internal packages are not part of the
// SDK API (Envelope is an alias so existing code using events.Envelope
// keeps compiling).

// Envelope is one event as delivered by events.subscribe and
// events.replay: {id, type, version, session_id, sequence, occurred_at,
// correlation?, causation?, payload}. Durable events have Sequence > 0;
// ephemeral events (and the SDK's synthetic client.* events) have
// Sequence 0.
type Envelope = events.Envelope

// IsDurable reports whether env is a durable (sequenced) event.
func IsDurable(env Envelope) bool { return env.Sequence > 0 }

// DecodePayload unmarshals an event payload into v.
func DecodePayload(env Envelope, v any) error {
	if len(env.Payload) == 0 {
		return json.Unmarshal([]byte("{}"), v)
	}
	if err := json.Unmarshal(env.Payload, v); err != nil {
		return fmt.Errorf("client: decode %s payload: %w", env.Type, err)
	}
	return nil
}

// Event type names (docs/protocol.md, docs/protocol/*.md).
const (
	EventSessionCreated       = "session.created"
	EventSessionUpdated       = "session.updated"
	EventSessionPaused        = "session.paused"
	EventSessionResumed       = "session.resumed"
	EventSessionCompleted     = "session.completed"
	EventSessionArchived      = "session.archived"
	EventSessionFailed        = "session.failed"
	EventSessionConfigChanged = "session.config_changed"

	EventTurnQueued        = "turn.queued"
	EventTurnStarted       = "turn.started"
	EventTurnStatusChanged = "turn.status_changed"
	EventTurnCompleted     = "turn.completed"
	EventTurnFailed        = "turn.failed"
	EventTurnCancelled     = "turn.cancelled"
	EventTurnInterrupted   = "turn.interrupted"
	// EventTurnSuspended and EventTurnResumed: a running turn handed to
	// the next daemon at a planned restart, and continued after a
	// restart or crash (feature turn_resume).
	EventTurnSuspended = "turn.suspended"
	EventTurnResumed   = "turn.resumed"

	EventMessageCreated = "message.created"
	EventMessageDelta   = "message.delta"  // ephemeral
	EventAgentThinking  = "agent.thinking" // ephemeral

	EventToolExecutionStarted   = "tool.execution.started"
	EventToolExecutionCompleted = "tool.execution.completed"
	EventToolExecutionFailed    = "tool.execution.failed"
	EventToolOutput             = "tool.output" // ephemeral

	EventPermissionRequested = "permission.requested"
	EventPermissionApproved  = "permission.approved"
	EventPermissionDenied    = "permission.denied"
	EventPermissionExpired   = "permission.expired"
	EventPermissionCancelled = "permission.cancelled"

	EventAgentStarted   = "agent.started"
	EventAgentCompleted = "agent.completed"
	EventAgentFailed    = "agent.failed"
	EventAgentProgress  = "agent.progress" // ephemeral

	EventCheckpointTaken = "checkpoint.taken"
	EventArtifactStored  = "artifact.stored"

	EventUsageRecorded = "usage.recorded"
	EventModelFallback = "model.fallback"

	// Synthetic events produced by SessionStream (never sent by the
	// daemon; Sequence 0, SessionID set, Payload a ClientEvent).
	EventClientDisconnected = "client.disconnected"
	EventClientReconnected  = "client.reconnected"
	EventClientBackfilled   = "client.backfilled"
)

// ---- results ----

// Item is a conversation item {id, session_id, turn_id, type, content,
// seq, created_at}. Content's shape depends on Type.
type Item struct {
	ID        string          `json:"id"`
	SessionID string          `json:"session_id"`
	TurnID    string          `json:"turn_id"`
	Type      string          `json:"type"`
	Content   json.RawMessage `json:"content"`
	Seq       int64           `json:"seq"`
	CreatedAt time.Time       `json:"created_at"`
}

// Worker is one execution worker.
type Worker struct {
	ID               string            `json:"id"`
	Type             string            `json:"type"`
	Status           string            `json:"status"`
	CurrentExecution string            `json:"current_execution,omitempty"`
	LastHeartbeat    *time.Time        `json:"last_heartbeat,omitempty"`
	LastError        string            `json:"last_error,omitempty"`
	Metadata         map[string]string `json:"metadata"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

// ToolDefinition describes one tool.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	// Effects ⊆ read, write, shell, network, agent.
	Effects []string `json:"effects"`
}

// Attachment is a client's attachment to a session.
type Attachment struct {
	ID         string    `json:"id"`
	SessionID  string    `json:"session_id"`
	ClientID   string    `json:"client_id"`
	Role       string    `json:"role"`
	AttachedAt time.Time `json:"attached_at"`
}

// Health is the runtime.health result. Status is "ok" or "degraded"
// (Database false).
type Health struct {
	Status   string `json:"status"`
	Version  string `json:"version"`
	UptimeMs int64  `json:"uptime_ms"`
	Database bool   `json:"database"`
	// BuildID and Executable name the binary the daemon runs (absent
	// from older daemons): its version, "+", the file's size and
	// modification time, and its path.
	BuildID    string `json:"build_id,omitempty"`
	Executable string `json:"executable,omitempty"`
}

// OutboxStats counts outbox entries by state.
type OutboxStats struct {
	Pending    int64 `json:"Pending"`
	Delivering int64 `json:"Delivering"`
	Delivered  int64 `json:"Delivered"`
	Dead       int64 `json:"Dead"`
}

// PermissionPolicy summarizes the permission engine.
type PermissionPolicy struct {
	DefaultEffect string `json:"default_effect"`
	Rules         int    `json:"rules"`
}

// RuntimeStatus is the runtime.status result.
type RuntimeStatus struct {
	Health           Health           `json:"health"`
	SessionsByStatus map[string]int64 `json:"sessions_by_status"`
	ActiveTurns      int              `json:"active_turns"`
	WorkersTotal     int              `json:"workers_total"`
	WorkersActive    int              `json:"workers_active"`
	Outbox           OutboxStats      `json:"outbox"`
	BusSubscribers   int              `json:"bus_subscribers"`
	EphemeralDropped int64            `json:"ephemeral_dropped"`
	Providers        []string         `json:"providers"`
	Tools            []string         `json:"tools"`
	ActorsRunning    int              `json:"actors_running"`
	PermissionPolicy PermissionPolicy `json:"permission_policy"`
}

// Capabilities is the runtime.capabilities result.
type Capabilities struct {
	ProtocolVersion string   `json:"protocol_version"`
	Version         string   `json:"version"`
	Methods         []string `json:"methods"`
	Transports      []string `json:"transports"`
	Roles           []string `json:"roles"`
	PermissionModes []string `json:"permission_modes"`
	EffortLevels    []string `json:"effort_levels"`
	Features        []string `json:"features"`
	// Sandbox reports the command sandbox's availability and missing
	// dependencies (nil from a daemon without one).
	Sandbox *SandboxCapability `json:"sandbox,omitempty"`
}

// Has reports whether the daemon advertises a feature string.
func (c *Capabilities) Has(feature string) bool {
	for _, f := range c.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// HasMethod reports whether the daemon serves a method.
func (c *Capabilities) HasMethod(method string) bool {
	for _, m := range c.Methods {
		if m == method {
			return true
		}
	}
	return false
}

// ReplayPage is one events.replay page. Cursor is the sequence of the
// last returned event (the request's after when the page is empty).
type ReplayPage struct {
	Events []Envelope `json:"events"`
	Cursor int64      `json:"cursor"`
}

// ---- event payloads ----

// SessionEvent is the payload of session.updated/paused/resumed/
// completed/archived/failed.
type SessionEvent struct {
	SessionID string `json:"session_id"`
	Status    string `json:"status"`
}

// SessionCreatedEvent is the payload of session.created.
type SessionCreatedEvent struct {
	SessionID        string `json:"session_id"`
	Status           string `json:"status"`
	Name             string `json:"name"`
	WorkspacePath    string `json:"workspace_path"`
	Kind             string `json:"kind"`
	ParentSessionID  string `json:"parent_session_id"`
	ParentTurnID     string `json:"parent_turn_id"`
	ParentCallID     string `json:"parent_call_id"`
	ForkedFromTurnID string `json:"forked_from_turn_id"`
}

// SessionConfigChangedEvent is the payload of session.config_changed
// ("" values were cleared).
type SessionConfigChangedEvent struct {
	SessionID string            `json:"session_id"`
	Changed   map[string]string `json:"changed"`
	By        string            `json:"by"`
}

// TurnEvent is the payload of the turn.* events. Fields not carried by
// a type are empty: From/Source (turn.started), From/To/Reason
// (turn.status_changed), Status/Error (completed, failed, cancelled,
// interrupted), Position/Source (turn.queued).
type TurnEvent struct {
	TurnID    string `json:"turn_id"`
	SessionID string `json:"session_id"`
	Status    string `json:"status,omitempty"`
	Error     string `json:"error,omitempty"`
	// ErrorCode and Retryable classify turn.failed (HUB-07).
	ErrorCode string `json:"error_code,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
	From      string `json:"from,omitempty"`
	To        string `json:"to,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Source    string `json:"source,omitempty"`
	Position  int    `json:"position,omitempty"`
	// turn.resumed (feature turn_resume): how many times a crash made
	// the turn resume, and the turn's tool calls by what the resume did
	// with them.
	ResumeCount      int      `json:"resume_count,omitempty"`
	MaxResumes       int      `json:"max_resumes,omitempty"`
	CompletedCalls   []string `json:"completed_calls,omitempty"`
	InterruptedCalls []string `json:"interrupted_calls,omitempty"`
	RerunCalls       []string `json:"rerun_calls,omitempty"`
}

// MessageCreatedEvent is the payload of message.created (fetch the item
// with conversation.get).
type MessageCreatedEvent struct {
	ItemID string `json:"item_id"`
	TurnID string `json:"turn_id"`
	Type   string `json:"type"`
}

// DeltaEvent is the payload of message.delta and agent.thinking. ItemID
// is the id the persisted assistant_message will have; Attempt changes
// when the model call was retried (discard deltas of earlier attempts).
type DeltaEvent struct {
	TurnID    string `json:"turn_id"`
	Iteration int    `json:"iteration"`
	ItemID    string `json:"item_id"`
	Index     int    `json:"index"`
	Attempt   int    `json:"attempt"`
	Delta     string `json:"delta"`
}

// ToolExecutionEvent is the payload of tool.execution.started/completed/
// failed.
type ToolExecutionEvent struct {
	TurnID     string `json:"turn_id"`
	CallID     string `json:"call_id,omitempty"`
	Tool       string `json:"tool"`
	Resource   string `json:"resource,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Reason     string `json:"reason,omitempty"` // failed
}

// ToolOutputEvent is the payload of tool.output (live shell output).
type ToolOutputEvent struct {
	TurnID string `json:"turn_id"`
	CallID string `json:"call_id"`
	Tool   string `json:"tool"`
	Stream string `json:"stream"` // stdout|stderr
	Chunk  string `json:"chunk"`
	Offset int64  `json:"offset"`
}

// PermissionEvent is the payload of permission.*. ExpiresAt and
// ResolvedAt are Unix nanoseconds. Input and Effects are set on
// permission.requested; ResolvedBy/Note on resolutions; Reason on
// permission.cancelled.
type PermissionEvent struct {
	ApprovalID  string          `json:"approval_id"`
	SessionID   string          `json:"session_id"`
	TurnID      string          `json:"turn_id"`
	CallID      string          `json:"call_id"`
	Tool        string          `json:"tool"`
	Operation   string          `json:"operation"`
	Resource    string          `json:"resource"`
	State       string          `json:"state"`
	Summary     string          `json:"summary"`
	RequestedBy string          `json:"requested_by"`
	ExpiresAt   int64           `json:"expires_at"`
	Input       json.RawMessage `json:"input,omitempty"`
	Effects     []string        `json:"effects,omitempty"`
	ResolvedBy  string          `json:"resolved_by,omitempty"`
	Note        string          `json:"note,omitempty"`
	ResolvedAt  int64           `json:"resolved_at,omitempty"`
	Reason      string          `json:"reason,omitempty"`
}

// AgentEvent is the payload of agent.started (Provider, Model),
// agent.completed (Iterations) and agent.failed (Error, Iteration).
type AgentEvent struct {
	TurnID     string `json:"turn_id"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	Iterations int    `json:"iterations,omitempty"`
	Iteration  int    `json:"iteration,omitempty"`
	Error      string `json:"error,omitempty"`
}

// AgentProgressEvent is the payload of agent.progress (ephemeral).
type AgentProgressEvent struct {
	Phase      string `json:"phase"`
	TurnID     string `json:"turn_id,omitempty"`
	Tool       string `json:"tool,omitempty"`
	CallID     string `json:"call_id,omitempty"`
	ApprovalID string `json:"approval_id,omitempty"`
	Summary    string `json:"summary,omitempty"`
}

// CheckpointEvent is the payload of checkpoint.taken.
type CheckpointEvent struct {
	CheckpointID string `json:"checkpoint_id"`
	TurnID       string `json:"turn_id"`
	Stage        string `json:"stage"`
}

// ArtifactStoredEvent is the payload of artifact.stored.
type ArtifactStoredEvent struct {
	ArtifactID  string `json:"artifact_id"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
}

// ClientEvent is the payload of the synthetic client.* events of a
// SessionStream.
type ClientEvent struct {
	// Cursor is the last durable sequence delivered before the event.
	Cursor int64 `json:"cursor"`
	// Reason is why the connection was lost (client.disconnected).
	Reason string `json:"reason,omitempty"`
	// Attempts counts the dials it took to reconnect
	// (client.reconnected).
	Attempts int `json:"attempts,omitempty"`
	// From and To bound the durable events recovered from the store
	// after a reconnect (client.backfilled): sequences From+1..To.
	From  int64 `json:"from,omitempty"`
	To    int64 `json:"to,omitempty"`
	Count int   `json:"count,omitempty"`
}

// DecodeEvent decodes an envelope's payload into the typed struct of
// its type (a pointer, e.g. *TurnEvent for turn.completed). Unknown
// types (including area events this SDK version does not know) return
// their raw payload as json.RawMessage, never an error.
func DecodeEvent(env Envelope) (any, error) {
	var v any
	switch env.Type {
	case EventSessionCreated:
		v = &SessionCreatedEvent{}
	case EventSessionUpdated, EventSessionPaused, EventSessionResumed, EventSessionCompleted, EventSessionArchived, EventSessionFailed:
		v = &SessionEvent{}
	case EventSessionConfigChanged:
		v = &SessionConfigChangedEvent{}
	case EventTurnQueued, EventTurnStarted, EventTurnStatusChanged, EventTurnCompleted, EventTurnFailed, EventTurnCancelled, EventTurnInterrupted,
		EventTurnSuspended, EventTurnResumed:
		v = &TurnEvent{}
	case EventMessageCreated:
		v = &MessageCreatedEvent{}
	case EventMessageDelta, EventAgentThinking:
		v = &DeltaEvent{}
	case EventToolExecutionStarted, EventToolExecutionCompleted, EventToolExecutionFailed:
		v = &ToolExecutionEvent{}
	case EventToolOutput:
		v = &ToolOutputEvent{}
	case EventPermissionRequested, EventPermissionApproved, EventPermissionDenied, EventPermissionExpired, EventPermissionCancelled:
		v = &PermissionEvent{}
	case EventAgentStarted, EventAgentCompleted, EventAgentFailed:
		v = &AgentEvent{}
	case EventAgentProgress:
		v = &AgentProgressEvent{}
	case EventCheckpointTaken:
		v = &CheckpointEvent{}
	case EventArtifactStored:
		v = &ArtifactStoredEvent{}
	case EventUsageRecorded:
		v = &UsageRecordedEvent{}
	case EventModelFallback:
		v = &ModelFallbackEvent{}
	case EventClientDisconnected, EventClientReconnected, EventClientBackfilled:
		v = &ClientEvent{}
	default:
		return append(json.RawMessage(nil), env.Payload...), nil
	}
	if err := DecodePayload(env, v); err != nil {
		return nil, err
	}
	return v, nil
}
