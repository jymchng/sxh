package client

import "context"

// Typed helpers for the core methods. The older helpers in client.go
// (Health, SessionCreate, SessionAttach, TurnSubmit, TurnCancel, Approve,
// Deny) keep returning maps for source compatibility.

// RuntimeHealth returns runtime.health.
func (c *Client) RuntimeHealth(ctx context.Context) (*Health, error) {
	var out Health
	if err := c.Do(ctx, "runtime.health", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RuntimeStatus returns runtime.status.
func (c *Client) RuntimeStatus(ctx context.Context) (*RuntimeStatus, error) {
	var out RuntimeStatus
	if err := c.Do(ctx, "runtime.status", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Capabilities returns runtime.capabilities.
func (c *Client) Capabilities(ctx context.Context) (*Capabilities, error) {
	var out Capabilities
	if err := c.Do(ctx, "runtime.capabilities", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateOptions are the session.create parameters.
type CreateOptions struct {
	Name           string `json:"name,omitempty"`
	WorkspacePath  string `json:"workspace_path"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// SessionCreateWith creates a session and returns it typed.
func (c *Client) SessionCreateWith(ctx context.Context, opts CreateOptions) (*Session, error) {
	var out Session
	if err := c.Do(ctx, "session.create", opts, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Attach attaches this client (its ClientID) to a session with a role
// (observer|controller|approver|admin).
func (c *Client) Attach(ctx context.Context, sessionID, role string) (*Attachment, error) {
	var out Attachment
	err := c.Do(ctx, "session.attach", map[string]any{
		"session_id": sessionID, "client_id": c.opts.ClientID, "role": role,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Detach removes this client's attachment.
func (c *Client) Detach(ctx context.Context, sessionID string) error {
	return c.Do(ctx, "session.detach", map[string]any{"session_id": sessionID, "client_id": c.opts.ClientID}, nil)
}

// TurnGet loads one turn.
func (c *Client) TurnGet(ctx context.Context, sessionID, turnID string) (*Turn, error) {
	var out Turn
	if err := c.Do(ctx, "turn.get", map[string]any{"session_id": sessionID, "turn_id": turnID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TurnList lists a session's turns.
func (c *Client) TurnList(ctx context.Context, sessionID string, limit int) ([]Turn, error) {
	var out struct {
		Turns []Turn `json:"turns"`
	}
	params := map[string]any{"session_id": sessionID}
	if limit > 0 {
		params["limit"] = limit
	}
	if err := c.Do(ctx, "turn.list", params, &out); err != nil {
		return nil, err
	}
	return out.Turns, nil
}

// TurnCancelTyped cancels a turn and returns it typed.
func (c *Client) TurnCancelTyped(ctx context.Context, sessionID, turnID string) (*Turn, error) {
	var out Turn
	if err := c.Do(ctx, "turn.cancel", map[string]any{"session_id": sessionID, "turn_id": turnID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ConversationList pages a session's items after afterSeq.
func (c *Client) ConversationList(ctx context.Context, sessionID string, afterSeq int64, limit int) ([]Item, error) {
	var out struct {
		Items []Item `json:"items"`
	}
	params := map[string]any{"session_id": sessionID, "after_seq": afterSeq}
	if limit > 0 {
		params["limit"] = limit
	}
	if err := c.Do(ctx, "conversation.list", params, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// ConversationGet loads one item.
func (c *Client) ConversationGet(ctx context.Context, itemID string) (*Item, error) {
	var out Item
	if err := c.Do(ctx, "conversation.get", map[string]any{"item_id": itemID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ConversationHistory loads a session's whole conversation.
func (c *Client) ConversationHistory(ctx context.Context, sessionID string) ([]Item, error) {
	var out struct {
		Items []Item `json:"items"`
	}
	if err := c.Do(ctx, "conversation.history", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// EventsReplay reads one page of durable events after a sequence;
// types optionally filters by event type.
func (c *Client) EventsReplay(ctx context.Context, sessionID string, after int64, limit int, types ...string) (*ReplayPage, error) {
	params := map[string]any{"session_id": sessionID, "after": after}
	if limit > 0 {
		params["limit"] = limit
	}
	if len(types) > 0 {
		params["types"] = types
	}
	var out ReplayPage
	if err := c.Do(ctx, "events.replay", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EventsLatest returns a session's latest durable sequence.
func (c *Client) EventsLatest(ctx context.Context, sessionID string) (seq int64, exists bool, err error) {
	var out struct {
		Sequence int64 `json:"sequence"`
		Exists   bool  `json:"exists"`
	}
	if err := c.Do(ctx, "events.latest", map[string]any{"session_id": sessionID}, &out); err != nil {
		return 0, false, err
	}
	return out.Sequence, out.Exists, nil
}

// PermissionList lists approvals (sessionID and state optional).
func (c *Client) PermissionList(ctx context.Context, sessionID, state string) ([]Approval, error) {
	params := map[string]any{}
	if sessionID != "" {
		params["session_id"] = sessionID
	}
	if state != "" {
		params["state"] = state
	}
	var out struct {
		Approvals []Approval `json:"approvals"`
	}
	if err := c.Do(ctx, "permission.list", params, &out); err != nil {
		return nil, err
	}
	return out.Approvals, nil
}

// PermissionGet loads one approval.
func (c *Client) PermissionGet(ctx context.Context, approvalID string) (*Approval, error) {
	var out Approval
	if err := c.Do(ctx, "permission.get", map[string]any{"approval_id": approvalID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PermissionDecide approves or denies an approval and returns it typed.
func (c *Client) PermissionDecide(ctx context.Context, approvalID string, approve bool, note string) (*Approval, error) {
	method := "permission.deny"
	if approve {
		method = "permission.approve"
	}
	var out Approval
	if err := c.Do(ctx, method, map[string]any{"approval_id": approvalID, "note": note}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WorkerList lists the execution workers.
func (c *Client) WorkerList(ctx context.Context) ([]Worker, error) {
	var out struct {
		Workers []Worker `json:"workers"`
	}
	if err := c.Do(ctx, "worker.list", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return out.Workers, nil
}

// ToolsList lists the daemon's tools.
func (c *Client) ToolsList(ctx context.Context) ([]ToolDefinition, error) {
	var out struct {
		Tools []ToolDefinition `json:"tools"`
	}
	if err := c.Do(ctx, "tools.list", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return out.Tools, nil
}
