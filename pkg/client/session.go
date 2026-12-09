package client

import (
	"context"
	"encoding/json"
	"time"
)

// Session is the public session representation (protocol DTO).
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
	// Lineage: Kind is primary|fork|subagent.
	Kind             string `json:"kind"`
	ParentSessionID  string `json:"parent_session_id,omitempty"`
	ParentTurnID     string `json:"parent_turn_id,omitempty"`
	ParentCallID     string `json:"parent_call_id,omitempty"`
	ForkedFromTurnID string `json:"forked_from_turn_id,omitempty"`
}

// Turn is the public turn representation (protocol DTO). Status is
// QUEUED for a turn accepted behind the session's active turn.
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
	// system (empty means user).
	Source string `json:"source,omitempty"`
	// ErrorCode and Retryable classify a FAILED turn (HUB-07).
	ErrorCode string `json:"error_code,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
}

// SessionListOptions filters session.list. Zero values mean "any".
type SessionListOptions struct {
	Status          string `json:"status,omitempty"`
	Kind            string `json:"kind,omitempty"` // primary|fork|subagent
	ParentSessionID string `json:"parent_session_id,omitempty"`
	WorkspacePath   string `json:"workspace_path,omitempty"`
	Limit           int    `json:"limit,omitempty"`
}

// SessionList lists sessions (most recent first) matching opts.
func (c *Client) SessionList(ctx context.Context, opts SessionListOptions) ([]Session, error) {
	var out struct {
		Sessions []Session `json:"sessions"`
	}
	if err := c.Do(ctx, "session.list", opts, &out); err != nil {
		return nil, err
	}
	return out.Sessions, nil
}

// SessionGet loads one session.
func (c *Client) SessionGet(ctx context.Context, sessionID string) (*Session, error) {
	var out Session
	if err := c.Do(ctx, "session.get", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ConfigureOptions are the session.configure fields. A nil field is left
// unchanged; a pointer to "" clears the value back to the daemon default.
// Changes apply from the session's next model call.
type ConfigureOptions struct {
	PermissionMode *string `json:"permission_mode,omitempty"`
	Provider       *string `json:"provider,omitempty"`
	Model          *string `json:"model,omitempty"`
	Effort         *string `json:"effort,omitempty"` // low|medium|high|xhigh|max
	SystemPrompt   *string `json:"system_prompt,omitempty"`
	// Profile switches the session's settings profile ("" = none);
	// approver role (docs/protocol/profiles.md).
	Profile *string `json:"profile,omitempty"`
	// Settings replaces the session's own settings object ("--settings";
	// "" clears it) and SettingSources limits the user, project and local
	// files that load ("user,project", "none"; "" = all). Approver role.
	Settings       any     `json:"settings,omitempty"`
	SettingSources *string `json:"setting_sources,omitempty"`
}

// String returns a pointer to v (for ConfigureOptions fields).
func String(v string) *string { return &v }

// SessionConfigure changes a session's runtime configuration (controller
// role required) and returns the updated session.
func (c *Client) SessionConfigure(ctx context.Context, sessionID string, opts ConfigureOptions) (*Session, error) {
	params := struct {
		SessionID string `json:"session_id"`
		ConfigureOptions
	}{SessionID: sessionID, ConfigureOptions: opts}
	var out Session
	if err := c.Do(ctx, "session.configure", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SubmitOptions tune turn.submit.
type SubmitOptions struct {
	IdempotencyKey string
	// Queue accepts the turn behind the session's active turn (status
	// QUEUED) instead of failing with a conflict while the session is
	// busy.
	Queue bool
	// Effort overrides the session's reasoning effort for this turn only
	// (low|medium|high|xhigh|max; "" = the session setting).
	Effort string
	// Delivery "turn_end" keeps a queued prompt from being delivered to
	// the running turn at a tool-round boundary (feature
	// queue_mid_turn); "" or "mid_turn" allows it.
	Delivery string
	// Command makes this a command turn (feature command_invocation):
	// input is the line the user typed, "/name args"; the conversation
	// keeps that line and the model gets the command's prompt after the
	// command tags.
	Command *SubmitCommand
}

// SubmitCommand is the command of a command turn: a custom command, a
// skill or an MCP prompt the user ran. Prompt is its expanded prompt
// (CommandsRenderWith with RenderOptions.Invocation).
type SubmitCommand struct {
	Name   string `json:"name"`
	Args   string `json:"args,omitempty"`
	Prompt string `json:"prompt"`
	// Notice is shown under the command line, never sent to the model
	// (RenderedCommand.Notice).
	Notice string `json:"notice,omitempty"`
	// Stacked: the commands that followed this one at the start of the
	// message (feature command_stack); Args is then the trailing text.
	Stacked []StackedCommand `json:"stacked,omitempty"`
}

// StackedCommand is one more command of a command turn.
type StackedCommand struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
}

// TurnSubmitWith submits one user request and returns the typed turn
// (status QUEUED when it was queued). Without Queue a busy session fails
// with an error matching IsConflict.
func (c *Client) TurnSubmitWith(ctx context.Context, sessionID, input string, opts SubmitOptions) (*Turn, error) {
	params := struct {
		SessionID      string         `json:"session_id"`
		Input          string         `json:"input"`
		IdempotencyKey string         `json:"idempotency_key,omitempty"`
		Queue          bool           `json:"queue,omitempty"`
		Effort         string         `json:"effort,omitempty"`
		Delivery       string         `json:"delivery,omitempty"`
		Command        *SubmitCommand `json:"command,omitempty"`
	}{sessionID, input, opts.IdempotencyKey, opts.Queue, opts.Effort, opts.Delivery, opts.Command}
	var out Turn
	if err := c.Do(ctx, "turn.submit", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TurnQueueList lists a session's queued turns, oldest (next to run)
// first.
func (c *Client) TurnQueueList(ctx context.Context, sessionID string) ([]Turn, error) {
	var out struct {
		Turns []Turn `json:"turns"`
	}
	if err := c.Do(ctx, "turn.queue.list", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return out.Turns, nil
}

// TurnQueueRemove removes a queued turn (it becomes CANCELLED). sessionID
// may be empty; the daemon resolves it from the turn.
func (c *Client) TurnQueueRemove(ctx context.Context, sessionID, turnID string) (*Turn, error) {
	params := struct {
		TurnID    string `json:"turn_id"`
		SessionID string `json:"session_id,omitempty"`
	}{turnID, sessionID}
	var out Turn
	if err := c.Do(ctx, "turn.queue.remove", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TerminateResult is the answer of session.terminate.
type TerminateResult struct {
	SessionID string `json:"session_id"`
	// Terminated is false when the session was already closed.
	Terminated     bool     `json:"terminated"`
	Status         string   `json:"status"`
	CancelledTurns int      `json:"cancelled_turns"`
	Children       []string `json:"children"`
}

// SessionTerminate stops a session for good (feature session_terminate,
// admin role): its turns are cancelled, its subagents terminated, its
// processes, monitors, schedules and goal stopped, and it moves to
// COMPLETED, which takes no further turns. History is kept.
// SessionArchive archives a session; reason is "" (= "other"), "clear",
// "resume", "logout" or "prompt_input_exit" (feature
// session_archive_reason; the SessionEnd hook's reason).
func (c *Client) SessionArchive(ctx context.Context, sessionID, reason string) (*Session, error) {
	params := map[string]any{"session_id": sessionID}
	if reason != "" {
		params["reason"] = reason
	}
	var out Session
	if err := c.Do(ctx, "session.archive", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionDeleteResult is the answer of session.delete.
type SessionDeleteResult struct {
	Deleted bool `json:"deleted"`
	// DeletedIDs lists the deleted sessions: the session first, then its
	// subagent descendants (feature session_delete_tree).
	DeletedIDs []string `json:"deleted_ids"`
}

// SessionDelete deletes an archived session for good, with its subagent
// descendants (admin role).
func (c *Client) SessionDelete(ctx context.Context, sessionID string) (*SessionDeleteResult, error) {
	var out SessionDeleteResult
	if err := c.Do(ctx, "session.delete", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SessionTerminate(ctx context.Context, sessionID string) (*TerminateResult, error) {
	var out TerminateResult
	if err := c.Do(ctx, "session.terminate", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ClientPrefs is a per-principal preference document (client.prefs.get /
// client.prefs.set, feature client_prefs).
type ClientPrefs struct {
	Key       string          `json:"key"`
	Principal string          `json:"principal"`
	Value     json.RawMessage `json:"value"`
	Revision  int64           `json:"revision"`
	UpdatedAt *time.Time      `json:"updated_at,omitempty"`
	UpdatedBy string          `json:"updated_by,omitempty"`
	Unchanged bool            `json:"unchanged,omitempty"`
}

// ClientPrefsGet reads the caller's principal's document under key
// (Revision 0 and Value null when none was written).
func (c *Client) ClientPrefsGet(ctx context.Context, key string) (*ClientPrefs, error) {
	var out ClientPrefs
	if err := c.Do(ctx, "client.prefs.get", map[string]any{"key": key}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ClientPrefsSet writes the document under key. expectedRevision < 0
// writes unconditionally; otherwise a stale revision is a -32002
// revision_mismatch.
func (c *Client) ClientPrefsSet(ctx context.Context, key string, value any, expectedRevision int64) (*ClientPrefs, error) {
	params := map[string]any{"key": key, "value": value}
	if expectedRevision >= 0 {
		params["expected_revision"] = expectedRevision
	}
	var out ClientPrefs
	if err := c.Do(ctx, "client.prefs.set", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
