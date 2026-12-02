package state

import (
	"encoding/json"
	"time"
)

// Approval events: permission.requested / approved / denied / expired /
// cancelled. Payload: {approval_id, session_id, turn_id, tool, operation,
// resource, state, expires_at (unix nanos), input?, call_id?, summary?,
// kind?, resolved_by?, note?}.

func init() {
	for _, typ := range []string{"permission.requested", "permission.approved", "permission.denied",
		"permission.expired", "permission.cancelled"} {
		Register(typ, reducePermission)
	}
}

type permPayload struct {
	ApprovalID     string          `json:"approval_id"`
	TurnID         string          `json:"turn_id"`
	Tool           string          `json:"tool"`
	Operation      string          `json:"operation"`
	Resource       string          `json:"resource"`
	State          string          `json:"state"`
	ExpiresAt      json.RawMessage `json:"expires_at"`
	Input          json.RawMessage `json:"input"`
	CallID         string          `json:"call_id"`
	Summary        string          `json:"summary"`
	Kind           string          `json:"kind"`
	ResolvedBy     string          `json:"resolved_by"`
	Note           string          `json:"note"`
	ResolutionNote string          `json:"resolution_note"`
	Scopes         []string        `json:"scopes"`
	ApprovalPrompt
}

// parseTimeish accepts unix nanoseconds (today's payload) or RFC 3339.
func parseTimeish(raw json.RawMessage) time.Time {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil && n > 0 {
		return time.Unix(0, n).UTC()
	}
	var t time.Time
	if json.Unmarshal(raw, &t) == nil {
		return t
	}
	return time.Time{}
}

func stateFromType(typ string) string {
	switch typ {
	case "permission.requested":
		return ApprovalPending
	case "permission.approved":
		return ApprovalApproved
	case "permission.denied":
		return ApprovalDenied
	case "permission.expired":
		return ApprovalExpired
	case "permission.cancelled":
		return ApprovalCancelled
	}
	return ""
}

func reducePermission(s *Session, e Event) Change {
	var p permPayload
	_ = e.Decode(&p)
	id := p.ApprovalID
	if e.Approval != nil && e.Approval.ID != "" {
		id = e.Approval.ID
	}
	if id == "" {
		return Change{}
	}
	var a Approval
	if e.Approval != nil && e.Approval.ID != "" {
		a = *e.Approval
	} else if old := s.approvals[id]; old != nil {
		a = *old
	}
	a.ID = id
	if a.SessionID == "" {
		a.SessionID = s.info.ID
	}
	if p.TurnID != "" {
		a.TurnID = p.TurnID
	}
	if p.Tool != "" {
		a.Tool = p.Tool
	}
	if p.Operation != "" {
		a.Operation = p.Operation
	}
	if p.Resource != "" {
		a.Resource = p.Resource
	}
	if len(p.Input) > 0 && string(p.Input) != "null" {
		a.Input = p.Input
	}
	if p.CallID != "" {
		a.CallID = p.CallID
	}
	if p.Summary != "" {
		a.Summary = p.Summary
	}
	if p.Kind != "" {
		a.Kind = p.Kind
	}
	if len(p.Scopes) > 0 {
		a.Scopes = p.Scopes
	}
	a.ApprovalPrompt = a.ApprovalPrompt.merge(p.ApprovalPrompt)
	if t := parseTimeish(p.ExpiresAt); !t.IsZero() {
		a.ExpiresAt = t
	}
	// The event type is authoritative for the decision; payload.state
	// distinguishes CANCELLED reported as permission.expired (audit §1.4).
	st := stateFromType(e.Type)
	if p.State != "" && st != ApprovalPending {
		st = p.State
	}
	// Never reopen a decided approval (requested is republished on
	// restart), and the first decision wins: a stray expiry after an
	// approval does not rewrite it.
	if old := s.approvals[id]; old != nil && !old.Pending() && (st == ApprovalPending || st != old.State) {
		return Change{}
	}
	a.State = st
	if p.ResolvedBy != "" {
		a.ResolvedBy = p.ResolvedBy
	}
	if p.Note != "" {
		a.ResolutionNote = p.Note
	} else if p.ResolutionNote != "" {
		a.ResolutionNote = p.ResolutionNote
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = e.At()
	}
	if at := e.At(); st != ApprovalPending && a.ResolvedAt == nil && !at.IsZero() {
		a.ResolvedAt = &at
	}
	a.UpdatedAt = e.At()
	stored := s.putApproval(&a)
	ch := Change{Approvals: true}
	if stored.CallID != "" {
		if call := s.calls[stored.CallID]; call != nil {
			s.Touch(call)
			ch.Items = []string{call.ID}
		}
	}
	return ch
}
