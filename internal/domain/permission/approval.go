// Package permission defines the durable permission-request (approval)
// aggregate. Approval requests survive daemon restarts: they are persisted
// before they are published and resolved by authorised approvers only.
package permission

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// State enumerates the approval lifecycle states.
type State string

const (
	Pending   State = "PENDING"
	Approved  State = "APPROVED"
	Denied    State = "DENIED"
	Expired   State = "EXPIRED"
	Cancelled State = "CANCELLED"
)

func (s State) String() string { return string(s) }

// Terminal reports whether the approval reached a final state.
func (s State) Terminal() bool { return s != Pending }

var transitions = map[State][]State{
	Pending:   {Approved, Denied, Expired, Cancelled},
	Approved:  {},
	Denied:    {},
	Expired:   {},
	Cancelled: {},
}

// CanTransition reports whether from may move directly to to.
func CanTransition(from, to State) bool {
	for _, t := range transitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// Request is one durable permission request.
type Request struct {
	ID             string
	SessionID      string
	TurnID         string
	Tool           string
	Operation      string
	Resource       string
	State          State
	RequestedBy    string
	ResolvedBy     string
	ResolutionNote string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ResolvedAt     *time.Time
	ExpiresAt      time.Time
	// Approval context (migration 0002): the raw tool input JSON, the
	// model's tool call id and a one-line human summary of what is being
	// approved (for execute_shell, the command).
	Input   json.RawMessage
	CallID  string
	Summary string
}

// InputOrEmpty returns the tool input, or an empty JSON object.
func (r *Request) InputOrEmpty() json.RawMessage {
	if len(r.Input) == 0 || !json.Valid(r.Input) {
		return json.RawMessage("{}")
	}
	return r.Input
}

// NewRequest creates a PENDING approval request.
func NewRequest(sessionID, turnID, tool, operation, resource, requestedBy string, ttl time.Duration) *Request {
	now := time.Now().UTC()
	return &Request{
		ID:          domain.NewApprovalID(),
		SessionID:   sessionID,
		TurnID:      turnID,
		Tool:        tool,
		Operation:   operation,
		Resource:    resource,
		State:       Pending,
		RequestedBy: requestedBy,
		CreatedAt:   now,
		UpdatedAt:   now,
		ExpiresAt:   now.Add(ttl),
	}
}

// Expired reports whether the approval deadline has passed.
func (r *Request) Expired(now time.Time) bool {
	return r.State == Pending && now.After(r.ExpiresAt)
}

// Resolve applies a terminal state. It returns an error for invalid
// transitions and for duplicate decisions (double approval is rejected).
func (r *Request) Resolve(to State, resolvedBy, note string) error {
	if !CanTransition(r.State, to) {
		return fmt.Errorf("permission: invalid transition %s -> %s", r.State, to)
	}
	now := time.Now().UTC()
	r.State = to
	r.ResolvedBy = resolvedBy
	r.ResolutionNote = note
	r.ResolvedAt = &now
	r.UpdatedAt = now
	return nil
}

// Validate checks identifiers and fields.
func (r *Request) Validate() error {
	if err := domain.ValidID(domain.PrefixApproval, r.ID); err != nil {
		return err
	}
	if err := domain.ValidID(domain.PrefixSession, r.SessionID); err != nil {
		return err
	}
	if r.Tool == "" {
		return fmt.Errorf("permission: tool is required")
	}
	if r.Operation == "" {
		return fmt.Errorf("permission: operation is required")
	}
	return nil
}

// ParseState converts a protocol string into a State.
func ParseState(s string) (State, error) {
	switch State(s) {
	case Pending, Approved, Denied, Expired, Cancelled:
		return State(s), nil
	}
	return "", fmt.Errorf("permission: unknown state %q", s)
}
