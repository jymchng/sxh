package client

// Typed helpers for subagents, agent definitions, inter-session messaging
// and the hub reads (docs/protocol/agents.md, docs/protocol/messaging.md).

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/events"
)

// AgentUsage is a token total. It is only present in results when the
// daemon recorded usage (never zero as a placeholder).
type AgentUsage struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	ModelCalls       int64 `json:"model_calls"`
	// CostMicroUSD covers priced calls only; UnpricedCalls counts calls
	// whose cost is unknown.
	CostMicroUSD  int64 `json:"cost_micro_usd"`
	UnpricedCalls int64 `json:"unpriced_calls"`
	// ToolCalls counts the tool calls the model made.
	ToolCalls int64 `json:"tool_calls"`
}

// AgentNode is one session of a session.tree result.
type AgentNode struct {
	SessionID           string       `json:"session_id"`
	Name                string       `json:"name"`
	Kind                string       `json:"kind"`
	ParentSessionID     string       `json:"parent_session_id,omitempty"`
	ParentTurnID        string       `json:"parent_turn_id,omitempty"`
	ParentCallID        string       `json:"parent_call_id,omitempty"`
	Depth               int          `json:"depth"`
	SessionStatus       string       `json:"session_status"`
	Status              string       `json:"status"`
	TurnStatus          string       `json:"turn_status,omitempty"`
	Description         string       `json:"description,omitempty"`
	SubagentType        string       `json:"subagent_type,omitempty"`
	Background          bool         `json:"background,omitempty"`
	Foreground          bool         `json:"foreground,omitempty"`
	Model               string       `json:"model,omitempty"`
	Activity            string       `json:"activity,omitempty"`
	Usage               *AgentUsage  `json:"usage,omitempty"`
	SubtreeUsage        *AgentUsage  `json:"subtree_usage,omitempty"`
	PendingApprovals    int          `json:"pending_approvals"`
	PendingInteractions int          `json:"pending_interactions"`
	QueuedMessages      int          `json:"queued_messages"`
	CreatedAt           time.Time    `json:"created_at"`
	UpdatedAt           time.Time    `json:"updated_at"`
	Children            []*AgentNode `json:"children"`
	// ApprovalTool and ApprovalSince describe the oldest pending approval.
	ApprovalTool  string     `json:"approval_tool,omitempty"`
	ApprovalSince *time.Time `json:"approval_since,omitempty"`
	// Waiting is set while the child's turn has ended but its run waits
	// on background work it started (feature subagent_waiting).
	Waiting *AgentWaiting `json:"waiting,omitempty"`
	// EndedAt is when the child's last run ended (nil while it runs).
	EndedAt *time.Time `json:"ended_at,omitempty"`
}

// AgentWaiting is the background work a child waits on.
type AgentWaiting struct {
	Shells int `json:"shells"`
	// Monitors counts the monitors among Shells.
	Monitors     int       `json:"monitors,omitempty"`
	Agents       int       `json:"agents"`
	Descriptions []string  `json:"descriptions,omitempty"`
	Since        time.Time `json:"since"`
}

// SessionTree returns the subagent tree rooted at sessionID.
func (c *Client) SessionTree(ctx context.Context, sessionID string) (*AgentNode, error) {
	var out struct {
		Root *AgentNode `json:"root"`
	}
	if err := c.Do(ctx, "session.tree", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return out.Root, nil
}

// OverviewEntry is one session of session.overview.
type OverviewEntry struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	// NameSource is "user" once session.update set the name (feature
	// session_name_source), "auto" for a name the daemon generated
	// (feature session_auto_name).
	NameSource string `json:"name_source,omitempty"`
	// Intent is the session's first prompt on one line (feature
	// overview_intent).
	Intent string `json:"intent,omitempty"`
	// PendingCommand is the oldest slash command replied to the session
	// from an agents view and not run yet (feature hub_commands).
	PendingCommand  string `json:"pending_command,omitempty"`
	WorkspacePath   string `json:"workspace_path"`
	Kind            string `json:"kind"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	RootSessionID   string `json:"root_session_id"`
	Depth           int    `json:"depth"`
	SessionStatus   string `json:"session_status"`
	Status          string `json:"status"`
	TurnID          string `json:"turn_id,omitempty"`
	TurnStatus      string `json:"turn_status,omitempty"`
	Activity        string `json:"activity,omitempty"`
	// Summary is a running background subagent's progress label
	// (feature agent_progress_summary).
	Summary string `json:"summary,omitempty"`
	// Error, ErrorCode and Retryable describe a failed session (HUB-07).
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
	// Stalled: the running turn made no progress for the daemon's stall
	// threshold; StalledSince is its last progress (HUB-03).
	Stalled             bool        `json:"stalled,omitempty"`
	StalledSince        *time.Time  `json:"stalled_since,omitempty"`
	PendingApprovals    int         `json:"pending_approvals"`
	PendingInteractions int         `json:"pending_interactions"`
	NeedsInput          bool        `json:"needs_input"`
	QueuedTurns         int         `json:"queued_turns"`
	QueuedMessages      int         `json:"queued_messages"`
	Children            int         `json:"children"`
	ChildrenRunning     int         `json:"children_running"`
	ChildrenNeedInput   int         `json:"children_needing_input"`
	AttachedClients     int         `json:"attached_clients"`
	Description         string      `json:"description,omitempty"`
	SubagentType        string      `json:"subagent_type,omitempty"`
	Usage               *AgentUsage `json:"usage,omitempty"`
	SubtreeUsage        *AgentUsage `json:"subtree_usage,omitempty"`
	LastActivityAt      time.Time   `json:"last_activity_at"`
	CreatedAt           time.Time   `json:"created_at"`
	UpdatedAt           time.Time   `json:"updated_at"`
	// Shell is the session's latest user shell command when that is its
	// latest run (feature overview_shell).
	Shell *OverviewShell `json:"shell,omitempty"`
	// HubHolder: the session only holds an agent hub (feature
	// hub_holder); hubs do not list it.
	HubHolder bool `json:"hub_holder,omitempty"`
	// Cleared: a /clear replaced the session and it ran nothing since
	// (feature overview_cleared); hubs and `sxh agents` do not list it.
	Cleared bool `json:"cleared,omitempty"`
	// Removed: the user removed the session from an agents view while
	// attached to it and it ran nothing since (feature
	// overview_removed); hubs and `sxh agents` do not list it.
	Removed bool `json:"removed,omitempty"`
	// ShellJob: the session was created for one shell job
	// (SessionShell with Job; feature shell_terminal).
	ShellJob bool `json:"shell_job,omitempty"`
	// StartError: the background session failed before it started, with
	// this detail (`exit 1 before init — error: unknown option '<flag>'`;
	// feature session_start_error); StartPrompt is the prompt it was
	// given.
	StartError  string `json:"start_error,omitempty"`
	StartPrompt string `json:"start_prompt,omitempty"`
	// Job is the session's job state once its latest turn ended; Busy:
	// its background agents or teammates are at work; BackgroundShells
	// counts its running background shells and monitors (feature
	// overview_working, with Status "working").
	Job              *OverviewJobState `json:"job_state,omitempty"`
	Busy             bool              `json:"busy,omitempty"`
	BackgroundShells int               `json:"background_shells,omitempty"`
}

// OverviewJobState is a session's job state in session.overview (Claude
// Code's state.json): State is working, blocked, done, failed or
// stopped; Tempo active, idle or blocked.
type OverviewJobState struct {
	State  string `json:"state"`
	Tempo  string `json:"tempo"`
	Needs  string `json:"needs,omitempty"`
	Detail string `json:"detail,omitempty"`
	Result string `json:"result,omitempty"`
}

// OverviewShell is a session's shell job in session.overview: State is
// running, done, failed or stopped.
type OverviewShell struct {
	ShellID   string    `json:"shell_id"`
	Command   string    `json:"command"`
	State     string    `json:"state"`
	ExitCode  int       `json:"exit_code"`
	Signal    string    `json:"signal,omitempty"`
	LastLine  string    `json:"last_line,omitempty"`
	StartedAt time.Time `json:"started_at"`
	OutputAt  time.Time `json:"output_at,omitzero"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
	// Waiting: the running command stopped at an unfinished line (a
	// prompt); the entry's status is needs_input (feature
	// overview_shell_waiting).
	Waiting bool `json:"waiting,omitempty"`
}

// OverviewOptions filters SessionOverview.
type OverviewOptions struct {
	WorkspacePath   string
	IncludeArchived bool
}

// Overview is the result of session.overview.
type Overview struct {
	Sessions    []OverviewEntry `json:"sessions"`
	GeneratedAt time.Time       `json:"generated_at"`
}

// SessionOverview returns every session with hub data.
func (c *Client) SessionOverview(ctx context.Context, o OverviewOptions) (*Overview, error) {
	params := map[string]any{}
	if o.WorkspacePath != "" {
		params["workspace_path"] = o.WorkspacePath
	}
	if o.IncludeArchived {
		params["include_archived"] = true
	}
	var out Overview
	if err := c.Do(ctx, "session.overview", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AgentCancelResult is the result of agent.cancel.
type AgentCancelResult struct {
	SessionID string `json:"session_id"`
	Cancelled bool   `json:"cancelled"`
	Status    string `json:"status"`
}

// AgentCancel stops a subagent child's active turn (controller on the
// child or on an ancestor).
func (c *Client) AgentCancel(ctx context.Context, childSessionID string) (*AgentCancelResult, error) {
	var out AgentCancelResult
	if err := c.Do(ctx, "agent.cancel", map[string]any{"session_id": childSessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AgentCancelAllResult is the result of agent.cancel_all.
type AgentCancelAllResult struct {
	SessionID string   `json:"session_id"`
	Stopped   []string `json:"stopped"`
	// Notice is the one notice the session's agent gets ("" when no
	// background agent was stopped).
	Notice string `json:"notice,omitempty"`
	// Row: the conversation got the `Background agents stopped` row.
	Row bool `json:"row,omitempty"`
}

// AgentCancelAll stops every running subagent below a session and tells
// its agent once (Claude Code's chat:killAgents). passive holds the
// notice for the session's next turn instead of starting one.
func (c *Client) AgentCancelAll(ctx context.Context, sessionID string, passive bool) (*AgentCancelAllResult, error) {
	var out AgentCancelAllResult
	if err := c.Do(ctx, "agent.cancel_all", map[string]any{"session_id": sessionID, "passive": passive}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AgentDefinition is one agent type (system prompt not included).
type AgentDefinition struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Tools          []string `json:"tools,omitempty"`
	Model          string   `json:"model,omitempty"`
	PermissionMode string   `json:"permission_mode,omitempty"`
	Color          string   `json:"color,omitempty"`
	Source         string   `json:"source"`
	Path           string   `json:"path,omitempty"`
	// DisallowedTools are removed from the child's tools; Warnings list
	// ignored frontmatter keys (the definition still loaded).
	DisallowedTools []string `json:"disallowed_tools,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

// AgentDefinitionDiagnostic is a definition file that did not load.
type AgentDefinitionDiagnostic struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// AgentDefinitions is the result of agent.definitions.list.
type AgentDefinitions struct {
	Definitions      []AgentDefinition           `json:"definitions"`
	Shadowed         []AgentDefinition           `json:"shadowed"`
	Diagnostics      []AgentDefinitionDiagnostic `json:"diagnostics"`
	WorkspaceTrusted bool                        `json:"workspace_trusted"`
	ProjectSkipped   bool                        `json:"project_skipped"`
}

// AgentDefinitions lists the agent types a session's task tool can
// select.
func (c *Client) AgentDefinitions(ctx context.Context, sessionID string) (*AgentDefinitions, error) {
	var out AgentDefinitions
	if err := c.Do(ctx, "agent.definitions.list", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SendMessageOptions configures SendMessage.
type SendMessageOptions struct {
	// FromSessionID sends on behalf of a session (controller on it);
	// empty sends a client relay (controller on the recipient).
	FromSessionID string
	// Wake starts a turn on an idle recipient (nil = the method default,
	// false).
	Wake           *bool
	IdempotencyKey string
	// Kind is text (default) or task; Summary a short preview label;
	// InReplyTo the message this answers; NotifyWhenIdle asks the
	// recipient for one idle notice (needs FromSessionID to receive it).
	Kind           string
	Summary        string
	InReplyTo      string
	NotifyWhenIdle bool
}

// SendMessageResult is the result of session.send_message.
type SendMessageResult struct {
	MessageID       string `json:"message_id"`
	Outcome         string `json:"outcome"` // queued | started_turn | resumed
	ToSessionID     string `json:"to_session_id"`
	ToName          string `json:"to_name,omitempty"`
	RecipientStatus string `json:"recipient_status"`
	QueuedMessages  int    `json:"queued_messages"`
	TurnID          string `json:"turn_id,omitempty"`
	Replayed        bool   `json:"replayed,omitempty"`
	ToHandle        string `json:"to_handle,omitempty"`
	InReplyTo       string `json:"in_reply_to,omitempty"`
	// Duplicate: an identical message was still waiting; its id is
	// returned and nothing new was stored.
	Duplicate bool `json:"duplicate,omitempty"`
}

// SendMessage sends text to a session. A refusal is an RPC conflict
// error; MessageRefusal extracts its reason.
func (c *Client) SendMessage(ctx context.Context, toSessionID, text string, o SendMessageOptions) (*SendMessageResult, error) {
	params := map[string]any{"to_session_id": toSessionID, "text": text}
	if o.FromSessionID != "" {
		params["from_session_id"] = o.FromSessionID
	}
	if o.Wake != nil {
		params["wake"] = *o.Wake
	}
	if o.IdempotencyKey != "" {
		params["idempotency_key"] = o.IdempotencyKey
	}
	if o.Kind != "" {
		params["kind"] = o.Kind
	}
	if o.Summary != "" {
		params["summary"] = o.Summary
	}
	if o.InReplyTo != "" {
		params["in_reply_to"] = o.InReplyTo
	}
	if o.NotifyWhenIdle {
		params["notify_when_idle"] = true
	}
	var out SendMessageResult
	if err := c.Do(ctx, "session.send_message", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MessageRefusal returns the refusal reason (unknown_target, self,
// target_archived, target_not_accepting, target_stopped, queue_full, ...)
// of a refused session.send_message, ok=false for any other error.
func MessageRefusal(err error) (reason string, ok bool) {
	var re *RPCError
	if !errors.As(err, &re) || !IsConflict(err) {
		return "", false
	}
	if m, isMap := re.Data.(map[string]any); isMap {
		if r, isStr := m["reason"].(string); isStr && r != "" {
			return r, true
		}
	}
	return "", false
}

// SessionMessage is one inter-session message.
type SessionMessage struct {
	MessageID       string     `json:"message_id"`
	FromSessionID   string     `json:"from_session_id"`
	FromLabel       string     `json:"from_label"`
	ToSessionID     string     `json:"to_session_id"`
	Relation        string     `json:"relation"`
	Text            string     `json:"text"`
	State           string     `json:"state"` // pending | delivered | failed
	Wake            bool       `json:"wake"`
	Hops            int        `json:"hops"` // agent-to-agent hops since the last client input
	Outcome         string     `json:"outcome,omitempty"`
	Failure         string     `json:"failure,omitempty"`
	DeliveredTurnID string     `json:"delivered_turn_id,omitempty"`
	ItemID          string     `json:"item_id,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	DeliveredAt     *time.Time `json:"delivered_at,omitempty"`
	Kind            string     `json:"kind"` // text | task | notice | protocol
	Summary         string     `json:"summary,omitempty"`
	InReplyTo       string     `json:"in_reply_to,omitempty"`
	NotifyWhenIdle  bool       `json:"notify_when_idle,omitempty"`
	DeliveredRound  int        `json:"delivered_round,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
}

// CancelMessage withdraws a message that is still pending
// (session.cancel_message; controller on the recipient). A message that is
// no longer pending is a conflict.
func (c *Client) CancelMessage(ctx context.Context, messageID string) (*SessionMessage, error) {
	var out struct {
		Message SessionMessage `json:"message"`
	}
	if err := c.Do(ctx, "session.cancel_message", map[string]any{"message_id": messageID}, &out); err != nil {
		return nil, err
	}
	return &out.Message, nil
}

// MessagesOptions filters SessionMessages.
type MessagesOptions struct {
	Direction string // inbox (default) | sent
	State     string // pending (alias queued) | delivered | failed | refused | expired | cancelled ("" = all)
	Limit     int
}

// SessionMessages is the result of session.messages.
type SessionMessages struct {
	Messages       []SessionMessage `json:"messages"`
	QueuedMessages int              `json:"queued_messages"`
	// AgentMessagesRefused: a human stopped this subagent; agents'
	// messages are refused until a human sends it input.
	AgentMessagesRefused bool `json:"agent_messages_refused"`
}

// SessionMessages lists a session's inbox or sent messages (newest
// first) and its undelivered count.
func (c *Client) SessionMessages(ctx context.Context, sessionID string, o MessagesOptions) (*SessionMessages, error) {
	params := map[string]any{"session_id": sessionID}
	if o.Direction != "" {
		params["direction"] = o.Direction
	}
	if o.State != "" {
		params["state"] = o.State
	}
	if o.Limit > 0 {
		params["limit"] = o.Limit
	}
	var out SessionMessages
	if err := c.Do(ctx, "session.messages", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Peer is a session another session can message.
type Peer struct {
	SessionID      string    `json:"session_id"`
	Name           string    `json:"name"`
	Handle         string    `json:"handle,omitempty"`
	Ref            string    `json:"ref,omitempty"` // short ref when the handle or title collides
	Workspace      string    `json:"workspace"`
	Relation       string    `json:"relation"`
	Kind           string    `json:"kind"`
	Status         string    `json:"status"`
	Description    string    `json:"description,omitempty"`
	QueuedMessages int       `json:"queued_messages"`
	LastActivityAt time.Time `json:"last_activity_at"`
}

// Peers is the result of session.peers.
type Peers struct {
	Self     Peer   `json:"self"`
	Parent   *Peer  `json:"parent,omitempty"`
	Children []Peer `json:"children"`
	Tree     []Peer `json:"tree"`
	Siblings []Peer `json:"siblings"`
	// Peers are the other live sessions (relation "other").
	Peers []Peer `json:"peers"`
	// Sessions is kept for older daemons (scope "all"); it is empty now
	// that every live session is addressable.
	Sessions []Peer `json:"sessions,omitempty"`
}

// SessionPeers lists the sessions a session's SendMessage tool can
// address (/peers, @ completion).
func (c *Client) SessionPeers(ctx context.Context, sessionID string) (*Peers, error) {
	return c.SessionPeersScoped(ctx, sessionID, "")
}

// SessionPeersScoped is SessionPeers with a scope: "addressable"
// (default) or "all".
func (c *Client) SessionPeersScoped(ctx context.Context, sessionID, scope string) (*Peers, error) {
	params := map[string]any{"session_id": sessionID}
	if scope != "" {
		params["scope"] = scope
	}
	var out Peers
	if err := c.Do(ctx, "session.peers", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- global lifecycle feed ----

// GlobalStream is an events.subscribe_all subscription: durable
// lifecycle events of every session on one stream. Events of one session
// arrive in sequence order; there is no order across sessions and no
// replay. The stream ends (C closed, Err set) when the server reports an
// overflow, the connection is lost, or Close is called; a client then
// reads SessionOverview and subscribes again.
type GlobalStream struct {
	C chan events.Envelope

	client *Client
	kinds  []string

	mu    sync.Mutex
	id    uint64
	queue []streamItem
	wake  chan struct{}

	stopOnce sync.Once
	done     chan struct{}
	finished chan struct{}
	errMu    sync.Mutex
	err      error
	dropped  atomic.Int64
}

// maxGlobalPending bounds the undelivered frames of a GlobalStream; the
// stream ends with an error beyond it.
const maxGlobalPending = 65536

// SubscribeAll opens the global lifecycle feed. kinds selects event
// types (exact names or "prefix.*"); nil uses the daemon's default set.
// It needs a streaming transport (Unix socket or WebSocket).
func (c *Client) SubscribeAll(ctx context.Context, kinds []string, buffer int) (*GlobalStream, error) {
	if c.pollMode {
		return nil, fmt.Errorf("client: events.subscribe_all needs a streaming transport")
	}
	params := map[string]any{}
	if len(kinds) > 0 {
		params["kinds"] = kinds
	}
	if buffer > 0 {
		params["buffer"] = buffer
	}
	var out struct {
		SubscriptionID uint64   `json:"subscription_id"`
		Kinds          []string `json:"kinds"`
	}
	if err := c.Do(ctx, "events.subscribe_all", params, &out); err != nil {
		return nil, err
	}
	g := &GlobalStream{
		C: make(chan events.Envelope, max(buffer, 64)), client: c, kinds: out.Kinds, id: out.SubscriptionID,
		wake: make(chan struct{}, 1), done: make(chan struct{}), finished: make(chan struct{}),
	}
	c.subsMu.Lock()
	if c.ended {
		c.subsMu.Unlock()
		return nil, c.errOrClosed()
	}
	if c.global == nil {
		c.global = map[uint64]*GlobalStream{}
	}
	c.global[g.id] = g
	for _, it := range c.orphans[g.id] {
		g.pushLocked(it)
	}
	trunc := c.orphanTrunc[g.id]
	delete(c.orphans, g.id)
	delete(c.orphanTrunc, g.id)
	c.subsMu.Unlock()
	if trunc {
		g.push(streamItem{kind: itemClosed, reason: "frames lost before the subscription was registered"})
	}
	go g.run()
	return g, nil
}

// SubscriptionID is the server subscription id.
func (g *GlobalStream) SubscriptionID() uint64 { return g.id }

// Kinds is the effective event selection.
func (g *GlobalStream) Kinds() []string { return g.kinds }

// Next returns the next event; ok=false when the stream ended (see Err)
// or ctx is done.
func (g *GlobalStream) Next(ctx context.Context) (events.Envelope, bool) {
	select {
	case env, ok := <-g.C:
		return env, ok
	case <-ctx.Done():
		return events.Envelope{}, false
	}
}

// Err reports why the stream ended (nil after Close).
func (g *GlobalStream) Err() error {
	g.errMu.Lock()
	defer g.errMu.Unlock()
	return g.err
}

// Done is closed once the stream ended and C was closed.
func (g *GlobalStream) Done() <-chan struct{} { return g.finished }

// Close ends the subscription (events.unsubscribe_all).
func (g *GlobalStream) Close() {
	g.stop(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = g.client.Do(ctx, "events.unsubscribe_all", map[string]any{"subscription_id": g.id}, nil)
}

func (g *GlobalStream) push(it streamItem) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pushLocked(it)
}

// pushLocked appends without taking subsMu (route holds it).
func (g *GlobalStream) pushLocked(it streamItem) {
	if len(g.queue) >= maxGlobalPending {
		g.dropped.Add(1)
		it = streamItem{kind: itemClosed, reason: "client buffer overflow"}
		g.queue = append(g.queue[:0], it)
	} else {
		g.queue = append(g.queue, it)
	}
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

func (g *GlobalStream) stop(err error) {
	g.stopOnce.Do(func() {
		g.errMu.Lock()
		g.err = err
		g.errMu.Unlock()
		close(g.done)
		g.client.subsMu.Lock()
		if cur, ok := g.client.global[g.id]; ok && cur == g {
			delete(g.client.global, g.id)
		}
		if len(g.client.retired) >= retiredMax {
			g.client.retired = map[uint64]struct{}{}
		}
		g.client.retired[g.id] = struct{}{}
		g.client.subsMu.Unlock()
	})
}

func (g *GlobalStream) run() {
	defer close(g.finished)
	defer close(g.C)
	for {
		g.mu.Lock()
		var it streamItem
		has := len(g.queue) > 0
		if has {
			it = g.queue[0]
			g.queue[0] = streamItem{}
			g.queue = g.queue[1:]
		}
		g.mu.Unlock()
		if !has {
			select {
			case <-g.wake:
				continue
			case <-g.done:
				return
			case <-g.client.Done():
				g.stop(&StreamClosedError{SubscriptionID: g.id, Reason: "connection lost", Err: g.client.Err()})
				return
			}
		}
		switch it.kind {
		case itemEvent:
			select {
			case g.C <- it.env:
			case <-g.done:
				return
			case <-g.client.Done():
				g.stop(&StreamClosedError{SubscriptionID: g.id, Reason: "connection lost", Err: g.client.Err()})
				return
			}
		case itemClosed, itemGap, itemEnd:
			reason := it.reason
			if reason == "" {
				reason = "closed by the server"
			}
			g.stop(&StreamClosedError{SubscriptionID: g.id, Reason: reason, Err: it.err})
			return
		}
	}
}

// AgentMoveResult is the result of agent.background and agent.foreground.
// Moved is false when the child already was there or its run is not
// running (Status then says how it ended).
type AgentMoveResult struct {
	SessionID  string `json:"session_id"`
	Moved      bool   `json:"moved"`
	Background bool   `json:"background"`
	Status     string `json:"status"`
}

// AgentBackground moves a running foreground child to the background: the
// parent's waiting task call returns and the parent is notified when the
// child finishes (feature agent_background; Ctrl+B).
func (c *Client) AgentBackground(ctx context.Context, childSessionID string) (*AgentMoveResult, error) {
	var out AgentMoveResult
	if err := c.Do(ctx, "agent.background", map[string]any{"session_id": childSessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AgentForeground brings a running background child to the foreground of
// the parent's clients (feature agent_foreground; `f` in the tasks dialog).
func (c *Client) AgentForeground(ctx context.Context, childSessionID string) (*AgentMoveResult, error) {
	var out AgentMoveResult
	if err := c.Do(ctx, "agent.foreground", map[string]any{"session_id": childSessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
