package client

import (
	"context"
	"encoding/json"
	"time"
)

// Typed helpers for questions and plan approval. See
// docs/protocol/interactions.md.

// Interaction states and kinds.
const (
	InteractionPending   = "PENDING"
	InteractionAnswered  = "ANSWERED"
	InteractionCancelled = "CANCELLED"
	InteractionExpired   = "EXPIRED"

	InteractionQuestion = "question"
	InteractionPlan     = "plan"
	// InteractionElicitation is an MCP server's request for input
	// (elicitation/create, EXT-10).
	InteractionElicitation = "elicitation"
)

// Interaction is a question to the user or a plan waiting for approval.
type Interaction struct {
	ID           string          `json:"id"`
	SessionID    string          `json:"session_id"`
	TurnID       string          `json:"turn_id,omitempty"`
	CallID       string          `json:"call_id,omitempty"`
	Kind         string          `json:"kind"` // question|plan
	Payload      json.RawMessage `json:"payload"`
	State        string          `json:"state"`
	Answer       json.RawMessage `json:"answer,omitempty"`
	AnsweredBy   string          `json:"answered_by,omitempty"`
	Note         string          `json:"note,omitempty"`
	ItemID       string          `json:"item_id"`
	RequiredRole string          `json:"required_role"` // controller|approver
	CreatedAt    time.Time       `json:"created_at"`
	ResolvedAt   *time.Time      `json:"resolved_at,omitempty"`
	ExpiresAt    *time.Time      `json:"expires_at,omitempty"`
}

// QuestionOption is one choice of a question.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Question is one question of an AskUserQuestion call.
type Question struct {
	Question    string           `json:"question"`
	Header      string           `json:"header,omitempty"`
	Options     []QuestionOption `json:"options"`
	MultiSelect bool             `json:"multi_select,omitempty"`
}

// PlanPayload is the payload of a plan interaction.
type PlanPayload struct {
	Plan     string `json:"plan"`
	PlanPath string `json:"plan_path,omitempty"`
	// AutoMode: the plan may be approved with NextMode "auto".
	AutoMode bool `json:"auto_mode,omitempty"`
}

// Questions decodes the payload of a question interaction.
func (i *Interaction) Questions() ([]Question, error) {
	var p struct {
		Questions []Question `json:"questions"`
	}
	err := json.Unmarshal(i.Payload, &p)
	return p.Questions, err
}

// Plan decodes the payload of a plan interaction.
func (i *Interaction) Plan() (PlanPayload, error) {
	var p PlanPayload
	err := json.Unmarshal(i.Payload, &p)
	return p, err
}

// ElicitationPayload is the payload of an elicitation interaction.
type ElicitationPayload struct {
	Server          string          `json:"server"`
	Message         string          `json:"message"`
	RequestedSchema json.RawMessage `json:"requested_schema"`
	// Mode is "form", or "url": the server asks the user to open URL;
	// the answer is accept (no content) or decline.
	Mode          string `json:"mode,omitempty"`
	Tool          string `json:"tool,omitempty"`
	URL           string `json:"url,omitempty"`
	ElicitationID string `json:"elicitation_id,omitempty"`
}

// Elicitation decodes the payload of an elicitation interaction.
func (i *Interaction) Elicitation() (ElicitationPayload, error) {
	var p ElicitationPayload
	err := json.Unmarshal(i.Payload, &p)
	return p, err
}

// ElicitationAnswer answers an elicitation: Action "accept" with the
// form's Content, or "decline". Cancelling is interaction.cancel.
type ElicitationAnswer struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// MCPTask is an MCP tool call moved to the background (mcp.tasks).
type MCPTask struct {
	ID          string     `json:"task_id"`
	SessionID   string     `json:"session_id"`
	TurnID      string     `json:"turn_id,omitempty"`
	CallID      string     `json:"call_id,omitempty"`
	Server      string     `json:"server"`
	Tool        string     `json:"tool"`
	Description string     `json:"description"`
	Status      string     `json:"status"` // running|completed|failed|stopped
	Error       string     `json:"error,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	MovedAt     time.Time  `json:"moved_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	// Kind is "event_subscription" for an McpEvents subscription
	// (feature mcp_events), with its Event, Delivery (push|poll) and
	// DeadlineAt; empty for a call moved to the background.
	Kind       string     `json:"kind,omitempty"`
	Event      string     `json:"event,omitempty"`
	Delivery   string     `json:"delivery,omitempty"`
	DeadlineAt *time.Time `json:"deadline_at,omitempty"`
}

// MCPTasks lists a session's MCP tasks, oldest first.
func (c *Client) MCPTasks(ctx context.Context, sessionID string) ([]MCPTask, error) {
	var out struct {
		Tasks []MCPTask `json:"tasks"`
	}
	if err := c.Do(ctx, "mcp.tasks", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return out.Tasks, nil
}

// MCPTaskStop stops a running MCP task; stopped is false when it had
// already ended.
func (c *Client) MCPTaskStop(ctx context.Context, sessionID, taskID string) (task MCPTask, stopped bool, err error) {
	var out struct {
		Task    MCPTask `json:"task"`
		Stopped bool    `json:"stopped"`
	}
	err = c.Do(ctx, "mcp.task_stop", map[string]any{"session_id": sessionID, "task_id": taskID}, &out)
	return out.Task, out.Stopped, err
}

// InteractionListOptions filters interaction.list.
type InteractionListOptions struct {
	SessionID string `json:"session_id,omitempty"`
	State     string `json:"state,omitempty"`
}

// InteractionList lists interactions, newest first.
func (c *Client) InteractionList(ctx context.Context, opts InteractionListOptions) ([]Interaction, error) {
	var out struct {
		Interactions []Interaction `json:"interactions"`
	}
	if err := c.Do(ctx, "interaction.list", opts, &out); err != nil {
		return nil, err
	}
	return out.Interactions, nil
}

// InteractionGet loads one interaction.
func (c *Client) InteractionGet(ctx context.Context, interactionID string) (*Interaction, error) {
	var out Interaction
	if err := c.Do(ctx, "interaction.get", map[string]any{"interaction_id": interactionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// QuestionAnswer answers a question interaction: Answers maps each
// question text to one label (string), several labels ([]string, only
// for multi_select questions) or free text (OtherAnswer).
type QuestionAnswer struct {
	Answers map[string]any `json:"answers"`
	// AFKTimeoutMs marks an answer no human gave: the client's question
	// dialog continued by itself after that many milliseconds without
	// input (Claude Code's afkTimeoutMs). Answers then holds what was
	// selected so far and may be empty.
	AFKTimeoutMs int64 `json:"afk_timeout_ms,omitempty"`
	// Images are pasted images (feature question_images): blocks
	// {"type":"image","media_type","data"} or {"type":"image","image_id"}.
	Images []map[string]any `json:"images,omitempty"`
}

// OtherAnswer is a free-text answer to a question.
type OtherAnswer struct {
	Other string `json:"other"`
}

// PlanDecision answers a plan interaction.
type PlanDecision struct {
	Approved bool `json:"approved"`
	// NextMode is acceptEdits, default (the default when empty) or, where
	// the plan payload says auto_mode, auto; only valid with Approved.
	NextMode string `json:"next_mode,omitempty"`
	Feedback string `json:"feedback,omitempty"`
}

// InteractionAnswer answers an interaction (controller for a question,
// approver for a plan). answer is a QuestionAnswer, a PlanDecision or any
// value with the same JSON shape. A second answer fails with a conflict
// (IsConflict) unless it repeats the winning answer's idempotency key.
func (c *Client) InteractionAnswer(ctx context.Context, interactionID string, answer any, idempotencyKey string) (*Interaction, error) {
	params := map[string]any{"interaction_id": interactionID, "answer": answer}
	if idempotencyKey != "" {
		params["idempotency_key"] = idempotencyKey
	}
	var out Interaction
	if err := c.Do(ctx, "interaction.answer", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// InteractionCancel declines an interaction (Esc in the dialog); the
// tool tells the model and the turn continues.
func (c *Client) InteractionCancel(ctx context.Context, interactionID, reason string) (*Interaction, error) {
	var out Interaction
	if err := c.Do(ctx, "interaction.cancel", map[string]any{"interaction_id": interactionID, "reason": reason}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PlanFile is a session's daemon-owned plan file.
type PlanFile struct {
	SessionID string     `json:"session_id"`
	Path      string     `json:"path"`
	Content   string     `json:"content"`
	Exists    bool       `json:"exists"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// PlanGet reads a session's plan file.
func (c *Client) PlanGet(ctx context.Context, sessionID string) (*PlanFile, error) {
	var out PlanFile
	if err := c.Do(ctx, "plan.get", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PlanUpdate replaces a session's plan file (controller role), e.g.
// after editing it in $EDITOR.
func (c *Client) PlanUpdate(ctx context.Context, sessionID, content string) (*PlanFile, error) {
	var out PlanFile
	if err := c.Do(ctx, "plan.update", map[string]any{"session_id": sessionID, "content": content}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
