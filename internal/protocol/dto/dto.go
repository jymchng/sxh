package dto

import (
	"encoding/json"
	"github.com/sxh-io/sxh/internal/settings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/domain/worker"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tools"
)

// Session is the public session representation.
type Session struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	WorkspacePath string            `json:"workspace_path"`
	Status        string            `json:"status"`
	CurrentTurnID string            `json:"current_turn_id,omitempty"`
	Config        map[string]string `json:"config"`
	// SocketPath is the session's own socket while it is open (feature
	// session_sockets; session.get only).
	SocketPath string `json:"socket_path,omitempty"`
	// ModelNotice says that the settings do not allow the model the
	// session names and which one runs instead (feature model_notice;
	// session.get and session.configure only).
	ModelNotice string            `json:"model_notice,omitempty"`
	Metadata    map[string]string `json:"metadata"`
	Version     int64             `json:"version"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
	// Lineage (migration 0002): kind is primary|fork|subagent.
	Kind             string `json:"kind"`
	ParentSessionID  string `json:"parent_session_id,omitempty"`
	ParentTurnID     string `json:"parent_turn_id,omitempty"`
	ParentCallID     string `json:"parent_call_id,omitempty"`
	ForkedFromTurnID string `json:"forked_from_turn_id,omitempty"`
}

// FromSession converts a domain session.
func FromSession(s *session.Session) *Session {
	if s == nil {
		return nil
	}
	kind := string(s.Kind)
	if kind == "" {
		kind = string(session.KindPrimary)
	}
	config := s.Config
	// Session settings ("--settings") and the launch environment
	// ("shell.env") may carry secrets: every reader of the session gets
	// the variable names only.
	inline, hidden1 := settings.RedactEnv(config["settings"])
	launch, hidden2 := settings.RedactEnvObject(config["shell.env"])
	managed, hidden3 := settings.RedactEnv(config["managed_settings"])
	if hidden1 || hidden2 || hidden3 {
		config = make(map[string]string, len(s.Config))
		for k, v := range s.Config {
			config[k] = v
		}
		if hidden1 {
			config["settings"] = inline
		}
		if hidden2 {
			config["shell.env"] = launch
		}
		if hidden3 {
			config["managed_settings"] = managed
		}
	}
	return &Session{
		ID: s.ID, Name: s.Name, WorkspacePath: s.WorkspacePath,
		Status: s.Status.String(), CurrentTurnID: s.CurrentTurnID,
		Config: config, Metadata: s.Metadata,
		Version: s.Version, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
		Kind: kind, ParentSessionID: s.ParentSessionID, ParentTurnID: s.ParentTurnID,
		ParentCallID: s.ParentCallID, ForkedFromTurnID: s.ForkedFromTurnID,
	}
}

// Turn is the public turn representation.
type Turn struct {
	ID          string            `json:"id"`
	SessionID   string            `json:"session_id"`
	Input       string            `json:"input"`
	Status      string            `json:"status"`
	Result      string            `json:"result,omitempty"`
	Error       string            `json:"error,omitempty"`
	ExecutionID string            `json:"execution_id,omitempty"`
	StartedAt   *time.Time        `json:"started_at,omitempty"`
	CompletedAt *time.Time        `json:"completed_at,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
	Metadata    map[string]string `json:"metadata"`
	// Source is who produced the input: user|monitor|message|schedule|
	// system (metadata key "source"; empty means user).
	Source string `json:"source,omitempty"`
	// ErrorCode and Retryable classify a FAILED turn (metadata keys
	// error_code / error_retryable; HUB-07).
	ErrorCode string `json:"error_code,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
	// ErrorMessage is Claude Code's user-facing text of the provider
	// failure that ended a FAILED turn ("API Error: ...", "Credit
	// balance is too low"; metadata key error_message).
	ErrorMessage string `json:"error_message,omitempty"`
}

// FromTurn converts a domain turn.
func FromTurn(t *turn.Turn) *Turn {
	if t == nil {
		return nil
	}
	out := &Turn{
		ID: t.ID, SessionID: t.SessionID, Input: t.Input, Status: t.Status.String(),
		Result: t.Result, Error: t.Error, ExecutionID: t.ExecutionID,
		StartedAt: t.StartedAt, CompletedAt: t.CompletedAt,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Metadata: t.PublicMetadata(),
		Source:    t.Metadata["source"],
		ErrorCode: t.Metadata["error_code"], Retryable: t.Metadata["error_retryable"] == "true",
	}
	if t.Status == turn.Failed {
		out.ErrorMessage = t.Metadata["error_message"]
	}
	return out
}

// FromTurns converts a list of turns.
func FromTurns(list []*turn.Turn) []*Turn {
	out := make([]*Turn, 0, len(list))
	for _, t := range list {
		out = append(out, FromTurn(t))
	}
	return out
}

// Item is the public conversation item.
type Item struct {
	ID        string          `json:"id"`
	SessionID string          `json:"session_id"`
	TurnID    string          `json:"turn_id"`
	Type      string          `json:"type"`
	Content   json.RawMessage `json:"content"`
	Seq       int64           `json:"seq"`
	CreatedAt time.Time       `json:"created_at"`
}

// FromItem converts a conversation item.
func FromItem(i *conversation.Item) *Item {
	if i == nil {
		return nil
	}
	return &Item{
		ID: i.ID, SessionID: i.SessionID, TurnID: i.TurnID,
		Type: string(i.Type), Content: i.Content, Seq: i.Seq, CreatedAt: i.CreatedAt,
	}
}

// Approval is the public permission request.
type Approval struct {
	ID             string     `json:"id"`
	SessionID      string     `json:"session_id"`
	TurnID         string     `json:"turn_id"`
	Tool           string     `json:"tool"`
	Operation      string     `json:"operation"`
	Resource       string     `json:"resource"`
	State          string     `json:"state"`
	RequestedBy    string     `json:"requested_by"`
	ResolvedBy     string     `json:"resolved_by,omitempty"`
	ResolutionNote string     `json:"resolution_note,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
	// Approval context (B9): the model's call id, the raw tool input and a
	// one-line human summary (for Bash, the command).
	CallID  string          `json:"call_id,omitempty"`
	Input   json.RawMessage `json:"input"`
	Summary string          `json:"summary,omitempty"`
}

// FromApproval converts an approval.
func FromApproval(p *permission.Request) *Approval {
	if p == nil {
		return nil
	}
	return &Approval{
		ID: p.ID, SessionID: p.SessionID, TurnID: p.TurnID, Tool: p.Tool,
		Operation: p.Operation, Resource: p.Resource, State: p.State.String(),
		RequestedBy: p.RequestedBy, ResolvedBy: p.ResolvedBy, ResolutionNote: p.ResolutionNote,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, ResolvedAt: p.ResolvedAt, ExpiresAt: p.ExpiresAt,
		CallID: p.CallID, Input: p.InputOrEmpty(), Summary: p.Summary,
	}
}

// Worker is the public worker representation.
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

// FromWorker converts a worker.
func FromWorker(w *worker.Worker) *Worker {
	if w == nil {
		return nil
	}
	return &Worker{
		ID: w.ID, Type: w.Type, Status: w.Status.String(),
		CurrentExecution: w.CurrentExecution, LastHeartbeat: w.LastHeartbeat,
		LastError: w.LastError, Metadata: w.Metadata,
		CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
	}
}

// EventFrame is the params of the "event" notification.
type EventFrame struct {
	SubscriptionID uint64          `json:"subscription_id"`
	SessionID      string          `json:"session_id"`
	Kind           string          `json:"kind"` // durable|ephemeral
	Envelope       events.Envelope `json:"envelope"`
}

// ToolDefinition is the public tool descriptor.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	// Effects: read|write|shell|network|agent.
	Effects []string `json:"effects"`
}

// AttachmentInfo describes one client attachment.
type AttachmentInfo struct {
	ID         string    `json:"id"`
	SessionID  string    `json:"session_id"`
	ClientID   string    `json:"client_id"`
	Role       string    `json:"role"`
	AttachedAt time.Time `json:"attached_at"`
}

// Health is the runtime.health result.
type Health struct {
	Status   string `json:"status"`
	Version  string `json:"version"`
	UptimeMs int64  `json:"uptime_ms"`
	Database string `json:"database"`
}

// RuntimeStatus is the runtime.status result.
type RuntimeStatus struct {
	Health
	SessionsByStatus map[string]int64 `json:"sessions_by_status"`
	ActiveTurns      int              `json:"active_turns"`
	Workers          int              `json:"workers"`
	ActiveWorkers    int              `json:"active_workers"`
	Outbox           map[string]int64 `json:"outbox"`
	Subscribers      int              `json:"subscribers"`
	Providers        []string         `json:"providers"`
	Tools            []string         `json:"tools"`
	Actors           int              `json:"actors"`
	Policy           map[string]any   `json:"policy"`
}

// SessionEventFrame wraps an event notification's session relevance for
// capability discovery.
type Capabilities struct {
	ProtocolVersion string   `json:"protocol_version"`
	Transports      []string `json:"transports"`
	Roles           []string `json:"roles"`
	Features        []string `json:"features"`
}

// FromItems converts a list of items.
func FromItems(items []*conversation.Item) []*Item {
	out := make([]*Item, 0, len(items))
	for _, it := range items {
		out = append(out, FromItem(it))
	}
	return out
}

// FromAttachment converts an attachment.
func FromAttachment(a *attachment.Attachment) *AttachmentInfo {
	if a == nil {
		return nil
	}
	return &AttachmentInfo{
		ID: a.ID, SessionID: a.SessionID, ClientID: a.ClientID,
		Role: string(a.Role), AttachedAt: a.AttachedAt,
	}
}

// FromApprovals converts approvals.
func FromApprovals(list []*permission.Request) []*Approval {
	out := make([]*Approval, 0, len(list))
	for _, p := range list {
		out = append(out, FromApproval(p))
	}
	return out
}

// FromWorkers converts workers.
func FromWorkers(list []*worker.Worker) []*Worker {
	out := make([]*Worker, 0, len(list))
	for _, w := range list {
		out = append(out, FromWorker(w))
	}
	return out
}

// FromToolDef converts one tool definition.
func FromToolDef(d tools.Definition) ToolDefinition {
	effects := make([]string, 0, len(d.Effects))
	for _, e := range d.Effects {
		effects = append(effects, string(e))
	}
	return ToolDefinition{Name: d.Name, Description: d.Description, InputSchema: d.InputSchema, Effects: effects}
}

// FromToolDefs converts tool definitions.
func FromToolDefs(defs []tools.Definition) []ToolDefinition {
	out := make([]ToolDefinition, 0, len(defs))
	for _, d := range defs {
		out = append(out, FromToolDef(d))
	}
	return out
}
