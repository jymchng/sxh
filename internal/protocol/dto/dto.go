// Package dto defines the public-protocol data transfer objects. Internal
// domain structures are never exposed on the wire; adapters convert
// aggregates into these shapes (see internal/server/convert.go).
package dto

import (
	"encoding/json"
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
	Metadata      map[string]string `json:"metadata"`
	Version       int64             `json:"version"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

// FromSession converts a domain session.
func FromSession(s *session.Session) *Session {
	if s == nil {
		return nil
	}
	return &Session{
		ID: s.ID, Name: s.Name, WorkspacePath: s.WorkspacePath,
		Status: s.Status.String(), CurrentTurnID: s.CurrentTurnID,
		Config: s.Config, Metadata: s.Metadata,
		Version: s.Version, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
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
}

// FromTurn converts a domain turn.
func FromTurn(t *turn.Turn) *Turn {
	if t == nil {
		return nil
	}
	return &Turn{
		ID: t.ID, SessionID: t.SessionID, Input: t.Input, Status: t.Status.String(),
		Result: t.Result, Error: t.Error, ExecutionID: t.ExecutionID,
		StartedAt: t.StartedAt, CompletedAt: t.CompletedAt,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Metadata: t.Metadata,
	}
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
	return ToolDefinition{Name: d.Name, Description: d.Description, InputSchema: d.InputSchema}
}

// FromToolDefs converts tool definitions.
func FromToolDefs(defs []tools.Definition) []ToolDefinition {
	out := make([]ToolDefinition, 0, len(defs))
	for _, d := range defs {
		out = append(out, FromToolDef(d))
	}
	return out
}
