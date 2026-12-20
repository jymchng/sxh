package client

import (
	"context"
	"encoding/json"
	"time"
)

// History helpers (docs/protocol/history.md): compaction, context
// accounting, fork, rewind, checkpoints, changes, export, side questions
// and the resume snapshot.

// CompactOptions configures session.compact. Set at most one of
// FromTurnID ("summarize from here") and UpToTurnID ("summarize up to
// here").
type CompactOptions struct {
	Instructions   string `json:"instructions,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	FromTurnID     string `json:"from_turn_id,omitempty"`
	UpToTurnID     string `json:"up_to_turn_id,omitempty"`
}

// SessionCompact starts a compaction turn (metadata kind=compaction).
func (c *Client) SessionCompact(ctx context.Context, sessionID string, opts CompactOptions) (*Turn, error) {
	params := map[string]any{"session_id": sessionID}
	mergeParams(params, opts)
	var out Turn
	if err := c.Do(ctx, "session.compact", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ContextBreakdown splits an estimate of the next request by origin.
type ContextBreakdown struct {
	System            int64 `json:"system"`
	Instructions      int64 `json:"instructions"`
	Tools             int64 `json:"tools"`
	Messages          int64 `json:"messages"`
	CompactionSummary int64 `json:"compaction_summary"`
	Memory            int64 `json:"memory"`
}

// ContextReport is the session.context result. EstimatedTokens and the
// breakdown are estimates; LastInputTokens (nil when unknown) is the
// provider-reported input of the last model call.
type ContextReport struct {
	SessionID           string           `json:"session_id"`
	Provider            string           `json:"provider"`
	Model               string           `json:"model"`
	ContextWindow       int64            `json:"context_window"`
	ContextWindowSource string           `json:"context_window_source"`
	EstimatedTokens     int64            `json:"estimated_tokens"`
	Estimated           bool             `json:"estimated"`
	LastInputTokens     *int64           `json:"last_input_tokens,omitempty"`
	LastInputTurnID     string           `json:"last_input_turn_id,omitempty"`
	Threshold           int64            `json:"threshold"`
	AutoCompact         bool             `json:"auto_compact"`
	AutoCompactRatio    float64          `json:"auto_compact_ratio"`
	Breakdown           ContextBreakdown `json:"breakdown"`
	Items               int              `json:"items"`
	Compactions         int              `json:"compactions"`
}

// SessionContext returns the session's context accounting.
func (c *Client) SessionContext(ctx context.Context, sessionID string) (*ContextReport, error) {
	var out ContextReport
	if err := c.Do(ctx, "session.context", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ForkOptions configures session.fork. Without AtTurnID the whole
// visible conversation is copied (--fork-session).
type ForkOptions struct {
	AtTurnID string `json:"at_turn_id,omitempty"`
	AtItemID string `json:"at_item_id,omitempty"` // feature fork_at_item
	Position string `json:"position,omitempty"`   // after (default) | before
	Name     string `json:"name,omitempty"`
}

// SessionFork creates a fork session and returns it.
func (c *Client) SessionFork(ctx context.Context, sessionID string, opts ForkOptions) (*Session, error) {
	params := map[string]any{"session_id": sessionID}
	mergeParams(params, opts)
	var out Session
	if err := c.Do(ctx, "session.fork", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RewindOptions configures session.rewind.
type RewindOptions struct {
	Mode     string `json:"mode,omitempty"`     // both (default) | conversation | code
	Position string `json:"position,omitempty"` // before (default) | after
	Force    bool   `json:"force,omitempty"`
	DryRun   bool   `json:"dry_run,omitempty"`
}

// RewindFile is the outcome for one path.
type RewindFile struct {
	Path   string `json:"path"`
	Action string `json:"action"` // restored|deleted|unchanged|conflict|skipped|failed
	Reason string `json:"reason,omitempty"`
}

// NotRestorable is a tool call whose effects a rewind cannot undo.
type NotRestorable struct {
	TurnID  string `json:"turn_id"`
	CallID  string `json:"call_id"`
	Tool    string `json:"tool"`
	Summary string `json:"summary,omitempty"`
	Reason  string `json:"reason"`
}

// RewindResult is the session.rewind result. Prompt is the input of the
// target turn when rewinding before it (put it back into the composer).
type RewindResult struct {
	RewindID      string          `json:"rewind_id,omitempty"`
	SessionID     string          `json:"session_id"`
	ToTurnID      string          `json:"to_turn_id"`
	Position      string          `json:"position"`
	Mode          string          `json:"mode"`
	BoundarySeq   int64           `json:"boundary_seq"`
	ItemsHidden   int64           `json:"items_hidden"`
	Prompt        string          `json:"prompt,omitempty"`
	Files         []RewindFile    `json:"files"`
	NotRestorable []NotRestorable `json:"not_restorable"`
	Forced        bool            `json:"forced"`
	DryRun        bool            `json:"dry_run"`
}

// SessionRewind rewinds a session to a turn. A conflict answers -32002
// "rewind_conflict" with data {files}.
func (c *Client) SessionRewind(ctx context.Context, sessionID, toTurnID string, opts RewindOptions) (*RewindResult, error) {
	params := map[string]any{"session_id": sessionID, "to_turn_id": toTurnID}
	mergeParams(params, opts)
	var out RewindResult
	if err := c.Do(ctx, "session.rewind", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionUnrewind makes the items hidden by a rewind visible again and
// returns how many were restored.
func (c *Client) SessionUnrewind(ctx context.Context, sessionID, rewindID string) (int64, error) {
	var out struct {
		ItemsRestored int64 `json:"items_restored"`
	}
	if err := c.Do(ctx, "session.unrewind", map[string]any{"session_id": sessionID, "rewind_id": rewindID}, &out); err != nil {
		return 0, err
	}
	return out.ItemsRestored, nil
}

// Checkpoint is one row of the rewind picker.
type Checkpoint struct {
	TurnID       string    `json:"turn_id"`
	Input        string    `json:"input"`
	InputPreview string    `json:"input_preview"`
	Source       string    `json:"source"`
	Status       string    `json:"status"`
	HasPrompt    bool      `json:"has_prompt"`
	FirstSeq     int64     `json:"first_seq"`
	LastSeq      int64     `json:"last_seq"`
	FilesChanged []string  `json:"files_changed"`
	Unrestorable []string  `json:"unrestorable"`
	CreatedAt    time.Time `json:"created_at"`
}

// SessionCheckpoints lists the turns a session can be rewound to.
func (c *Client) SessionCheckpoints(ctx context.Context, sessionID string) ([]Checkpoint, error) {
	var out struct {
		Checkpoints []Checkpoint `json:"checkpoints"`
	}
	if err := c.Do(ctx, "session.checkpoints", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return out.Checkpoints, nil
}

// FileChange is one path a turn changed.
type FileChange struct {
	Path            string `json:"path"`
	Status          string `json:"status"` // added|modified|deleted|unknown
	BeforeExisted   bool   `json:"before_existed"`
	BeforeSHA256    string `json:"before_sha256,omitempty"`
	BeforeSize      int64  `json:"before_size"`
	AfterState      string `json:"after_state"`
	AfterSHA256     string `json:"after_sha256,omitempty"`
	Calls           int    `json:"calls"`
	Restorable      bool   `json:"restorable"`
	Skipped         string `json:"skipped,omitempty"`
	Rewound         bool   `json:"rewound"`
	Diff            string `json:"diff,omitempty"`
	DiffUnavailable string `json:"diff_unavailable,omitempty"`
}

// TurnChanges groups the changes of one turn.
type TurnChanges struct {
	TurnID string       `json:"turn_id"`
	Files  []FileChange `json:"files"`
}

// ChangesOptions configures session.changes.
type ChangesOptions struct {
	TurnID       string `json:"turn_id,omitempty"`
	Diff         bool   `json:"diff,omitempty"`
	ContextLines int    `json:"context_lines,omitempty"`
}

// SessionChanges lists per-turn file changes (for /diff).
func (c *Client) SessionChanges(ctx context.Context, sessionID string, opts ChangesOptions) ([]TurnChanges, error) {
	params := map[string]any{"session_id": sessionID}
	mergeParams(params, opts)
	var out struct {
		Turns []TurnChanges `json:"turns"`
	}
	if err := c.Do(ctx, "session.changes", params, &out); err != nil {
		return nil, err
	}
	return out.Turns, nil
}

// ExportOptions configures session.export.
type ExportOptions struct {
	Format        string `json:"format,omitempty"` // markdown (default) | text | jsonl
	IncludeTools  *bool  `json:"include_tools,omitempty"`
	MaxToolOutput int    `json:"max_tool_output,omitempty"`
}

// SessionExport renders the session's visible conversation.
func (c *Client) SessionExport(ctx context.Context, sessionID string, opts ExportOptions) (string, error) {
	params := map[string]any{"session_id": sessionID}
	mergeParams(params, opts)
	var out struct {
		Content string `json:"content"`
	}
	if err := c.Do(ctx, "session.export", params, &out); err != nil {
		return "", err
	}
	return out.Content, nil
}

// SideQueryResult is the answer to a side question (/btw). It is not
// stored in the session.
type SideQueryResult struct {
	QueryID  string `json:"query_id"`
	Answer   string `json:"answer"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Usage    *struct {
		InputTokens      int64 `json:"input_tokens"`
		OutputTokens     int64 `json:"output_tokens"`
		CacheReadTokens  int64 `json:"cache_read_tokens,omitempty"`
		CacheWriteTokens int64 `json:"cache_write_tokens,omitempty"`
	} `json:"usage,omitempty"`
	// Synthetic: the answer is the daemon's text in place of the model's
	// (the request failed: "(API error: …)"; the model called a tool
	// instead of answering). Feature side_query_synthetic.
	Synthetic bool `json:"synthetic,omitempty"`
}

// SessionSideQuery asks a side question about the session. Pass a
// queryID to be able to cancel it with SessionSideQueryCancel; the
// answer also streams as ephemeral side_query.delta events.
func (c *Client) SessionSideQuery(ctx context.Context, sessionID, question, queryID string) (*SideQueryResult, error) {
	params := map[string]any{"session_id": sessionID, "question": question}
	if queryID != "" {
		params["query_id"] = queryID
	}
	var out SideQueryResult
	if err := c.Do(ctx, "session.side_query", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionSideQueryCancel cancels a running side query.
func (c *Client) SessionSideQueryCancel(ctx context.Context, sessionID, queryID string) (bool, error) {
	var out struct {
		Cancelled bool `json:"cancelled"`
	}
	if err := c.Do(ctx, "session.side_query.cancel", map[string]any{"session_id": sessionID, "query_id": queryID}, &out); err != nil {
		return false, err
	}
	return out.Cancelled, nil
}

// SessionSnapshot is the resume snapshot: paint it, then subscribe from
// Cursor. Extra holds module fields (pending_interactions, latest_todos,
// usage_totals, processes, ...) as raw JSON; absent data is absent.
//
// The history fields (Items to FirstSeq) are set by a daemon with the
// feature session_snapshot_tail when the snapshot is asked for with a
// tail (SessionSnapshotTail): the newest items, the turns and approvals
// they need, the number of visible items, and whether older items exist
// before FirstSeq (ConversationBefore pages them in).
type SessionSnapshot struct {
	Session          Session            `json:"session"`
	Cursor           int64              `json:"cursor"`
	ActiveTurn       *Turn              `json:"active_turn,omitempty"`
	QueuedTurns      []Turn             `json:"queued_turns"`
	PendingApprovals []json.RawMessage  `json:"pending_approvals"`
	PendingSteers    []PendingSteer     `json:"pending_steers,omitempty"`
	ToolTails        []ToolOutputTail   `json:"tool_tails,omitempty"`
	LastSeq          int64              `json:"last_seq,omitempty"`
	LatestCompaction *CompactionRef     `json:"latest_compaction,omitempty"`
	Items            []ConversationItem `json:"items,omitempty"`
	ItemsTotal       int64              `json:"items_total,omitempty"`
	Turns            []Turn             `json:"turns,omitempty"`
	Approvals        []Approval         `json:"approvals,omitempty"`
	HasMore          bool               `json:"has_more,omitempty"`
	FirstSeq         int64              `json:"first_seq,omitempty"`
	// Tail reports that the answer holds the history fields (the
	// daemon has session_snapshot_tail and a tail was asked for).
	Tail  bool                       `json:"-"`
	Extra map[string]json.RawMessage `json:"-"`
}

// PendingSteer is steering input not yet delivered to its turn.
type PendingSteer struct {
	InputID   string    `json:"input_id"`
	TurnID    string    `json:"turn_id"`
	Input     string    `json:"input"`
	CreatedAt time.Time `json:"created_at"`
}

// CompactionRef names the latest compaction of a session.
type CompactionRef struct {
	ItemID     string `json:"item_id"`
	FromSeq    int64  `json:"from_seq"`
	ThroughSeq int64  `json:"through_seq"`
	Automatic  bool   `json:"automatic"`
}

var snapshotKnown = map[string]bool{
	"session": true, "cursor": true, "active_turn": true, "queued_turns": true, "pending_approvals": true,
	"pending_steers": true, "tool_tails": true, "last_seq": true, "latest_compaction": true,
	"items": true, "items_total": true, "turns": true, "approvals": true, "has_more": true, "first_seq": true,
}

// DefaultTailItems is the tail SessionSnapshotTail asks for when it is
// given no size (two screens and more).
const DefaultTailItems = 200

// SessionSnapshotGet returns the resume snapshot of a session.
func (c *Client) SessionSnapshotGet(ctx context.Context, sessionID string) (*SessionSnapshot, error) {
	return c.sessionSnapshot(ctx, map[string]any{"session_id": sessionID})
}

// SessionSnapshotTail is the one attach call (PERF-WIRE-16,
// PERF-HIST-01): the resume snapshot with the newest tailItems items
// (0: DefaultTailItems; negative: every item, with every turn and
// approval, as ConversationHistory, TurnList and PermissionList return
// them). A daemon without the feature session_snapshot_tail answers
// without the history fields: Tail is then false and the caller loads
// the history the older way.
func (c *Client) SessionSnapshotTail(ctx context.Context, sessionID string, tailItems int) (*SessionSnapshot, error) {
	if tailItems == 0 {
		tailItems = DefaultTailItems
	}
	return c.sessionSnapshot(ctx, map[string]any{"session_id": sessionID, "tail_items": tailItems})
}

// sessionSnapshot decodes the answer once (PERF-HIST-07): the known
// members into the struct, the others kept raw in Extra.
func (c *Client) sessionSnapshot(ctx context.Context, params map[string]any) (*SessionSnapshot, error) {
	var raw json.RawMessage
	if err := c.Do(ctx, "session.snapshot", params, &raw); err != nil {
		return nil, err
	}
	var out SessionSnapshot
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	err := objectMembers(raw, func(name string, value json.RawMessage) {
		if name == "items_total" {
			out.Tail = true
		}
		if !snapshotKnown[name] {
			if out.Extra == nil {
				out.Extra = map[string]json.RawMessage{}
			}
			out.Extra[name] = append(json.RawMessage(nil), value...)
		}
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ConversationPage is a page of older items (conversation.list
// {before_seq}, feature conversation_list_before): the items in
// sequence order, the turns and approvals they need, and whether older
// items exist before FirstSeq.
type ConversationPage struct {
	Items     []ConversationItem `json:"items"`
	Turns     []Turn             `json:"turns"`
	Approvals []Approval         `json:"approvals"`
	HasMore   bool               `json:"has_more"`
	FirstSeq  int64              `json:"first_seq"`
}

// ConversationBefore returns the limit items before beforeSeq (limit 0:
// all of them), with the turns and approvals they need; pass the
// FirstSeq of the newer page (or snapshot) held. The pages before a
// snapshot's tail together hold the whole conversation, and every turn
// and approval of the session. Daemons without the feature
// conversation_list_before ignore before_seq (they list from the
// start).
func (c *Client) ConversationBefore(ctx context.Context, sessionID string, beforeSeq int64, limit int) (*ConversationPage, error) {
	params := map[string]any{"session_id": sessionID, "before_seq": beforeSeq}
	if limit > 0 {
		params["limit"] = limit
	}
	var out ConversationPage
	if err := c.Do(ctx, "conversation.list", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ConversationItem is a conversation item; Rewound is set on items
// hidden by a rewind (listed only with includeRewound).
type ConversationItem struct {
	ID        string          `json:"id"`
	SessionID string          `json:"session_id"`
	TurnID    string          `json:"turn_id"`
	Type      string          `json:"type"`
	Content   json.RawMessage `json:"content"`
	Seq       int64           `json:"seq"`
	CreatedAt time.Time       `json:"created_at"`
	Rewound   bool            `json:"rewound,omitempty"`
}

// ConversationListWith pages the conversation (limit 0 = all).
func (c *Client) ConversationListWith(ctx context.Context, sessionID string, afterSeq int64, limit int, includeRewound bool) ([]ConversationItem, error) {
	params := map[string]any{"session_id": sessionID, "after_seq": afterSeq}
	if limit > 0 {
		params["limit"] = limit
	}
	if includeRewound {
		params["include_rewound"] = true
	}
	var out struct {
		Items []ConversationItem `json:"items"`
	}
	if err := c.Do(ctx, "conversation.list", params, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// mergeParams copies the JSON fields of opts into params.
func mergeParams(params map[string]any, opts any) {
	b, err := json.Marshal(opts)
	if err != nil {
		return
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return
	}
	for k, v := range m {
		params[k] = v
	}
}
