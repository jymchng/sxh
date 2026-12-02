package dto

import (
	"encoding/json"
	"time"
)

// Interaction is a question to the user or a plan waiting for approval.
type Interaction struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	TurnID    string `json:"turn_id,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	// Kind is question|plan.
	Kind string `json:"kind"`
	// Payload is {questions: [...]} for a question and {plan, plan_path}
	// for a plan.
	Payload json.RawMessage `json:"payload"`
	// State is PENDING|ANSWERED|CANCELLED|EXPIRED.
	State string `json:"state"`
	// Answer is set when State is ANSWERED.
	Answer     json.RawMessage `json:"answer,omitempty"`
	AnsweredBy string          `json:"answered_by,omitempty"`
	// Note is the reason of a cancellation or expiry.
	Note string `json:"note,omitempty"`
	// ItemID is the question/plan conversation item.
	ItemID string `json:"item_id"`
	// RequiredRole is the attachment role needed to answer: controller
	// for a question, approver for a plan.
	RequiredRole string     `json:"required_role"`
	CreatedAt    time.Time  `json:"created_at"`
	ResolvedAt   *time.Time `json:"resolved_at,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}

// Plan is a session's plan file.
type Plan struct {
	SessionID string     `json:"session_id"`
	Path      string     `json:"path"`
	Content   string     `json:"content"`
	Exists    bool       `json:"exists"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}
