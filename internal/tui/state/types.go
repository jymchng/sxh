// Package state is the TUI's authoritative mirror of daemon state for one
// session: session info, turns, conversation items, approvals, workers,
// usage, plus an ephemeral streaming overlay. It is a pure reducer: Apply
// takes durable events (idempotent by sequence, gap-safe) and
// ApplyEphemeral takes live signals. The UI never mutates it directly:
// intents become RPCs whose effects come back as events.
//
// Reducers are registered per event type (Register) so later features add
// their events in their own files without editing a central switch, and
// can keep private per-session data with Session.Ext / SetExt.
//
// Wire-shaped records here carry JSON tags matching docs/protocol.md; the
// daemonlink package decodes RPC results directly into them (plan A4: the
// TUI keeps its own wire types; it never imports internal/protocol/dto).
package state

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
)

// Turn statuses (daemon strings).
const (
	TurnPending            = "PENDING"
	TurnQueued             = "QUEUED"
	TurnRunning            = "RUNNING"
	TurnWaitingForApproval = "WAITING_FOR_APPROVAL"
	TurnWaitingForInput    = "WAITING_FOR_INPUT"
	TurnCompleted          = "COMPLETED"
	TurnFailed             = "FAILED"
	TurnCancelled          = "CANCELLED"
	TurnInterrupted        = "INTERRUPTED"
)

// Item types (daemon strings).
const (
	ItemUser       = "user_message"
	ItemAssistant  = "assistant_message"
	ItemToolCall   = "tool_call"
	ItemToolResult = "tool_result"
	ItemSystem     = "system"
	// ItemAPISystem is model context the daemon announces (environment,
	// model, deferred tools, skills, date); clients do not show it.
	ItemAPISystem = "api_system"
	ItemReasoning = "reasoning"
)

// Approval states.
const (
	ApprovalPending   = "PENDING"
	ApprovalApproved  = "APPROVED"
	ApprovalDenied    = "DENIED"
	ApprovalExpired   = "EXPIRED"
	ApprovalCancelled = "CANCELLED"
)

// IsTerminalTurn reports a finished turn status.
func IsTerminalTurn(status string) bool {
	switch status {
	case TurnCompleted, TurnFailed, TurnCancelled:
		return true
	}
	return false
}

// IsActiveTurn reports a turn that is executing or blocked on a human.
func IsActiveTurn(status string) bool {
	switch status {
	case TurnRunning, TurnWaitingForApproval, TurnWaitingForInput, TurnPending:
		return true
	}
	return false
}

// SessionInfo is the daemon's Session DTO.
type SessionInfo struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	WorkspacePath string            `json:"workspace_path"`
	Status        string            `json:"status"`
	CurrentTurnID string            `json:"current_turn_id,omitempty"`
	Config        map[string]string `json:"config"`
	Metadata      map[string]string `json:"metadata"`
	// ModelNotice: the settings do not allow the model the session names
	// (session.get, session.configure; feature model_notice).
	ModelNotice string    `json:"model_notice,omitempty"`
	Version     int64     `json:"version"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Turn is the daemon's Turn DTO plus fields the reducer derives.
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
	// ErrorMessage is Claude Code's text of the provider failure that
	// ended a failed turn ("API Error: ...", "Credit balance is too
	// low"); "" from older daemons and for other failures.
	ErrorMessage string `json:"error_message,omitempty"`

	// Derived from events (never from guesses).
	QueuePos     int    `json:"-"` // from turn.queued
	StatusReason string `json:"-"` // from turn.status_changed
	Provider     string `json:"-"` // from agent.started / usage.recorded
	Model        string `json:"-"`
	Usage        Usage  `json:"-"`
	Rev          int64  `json:"-"`
}

// MetaInterruptedBy is the turn metadata naming what cancelled the turn
// (InterruptedBySendNow: send now cut it so the queued prompts run at
// once; docs/protocol/turns.md "Send now").
const (
	MetaInterruptedBy    = "interrupted_by"
	InterruptedBySendNow = "send_now"
)

// CutBySendNow reports a turn send now cancelled.
func (t *Turn) CutBySendNow() bool { return t.Metadata[MetaInterruptedBy] == InterruptedBySendNow }

// SourceUser is the source of a turn the user submitted.
const SourceUser = "user"

// Source is who produced the turn's input (metadata "source"): "user"
// (also when the daemon does not say), or "monitor", "message",
// "schedule", "system", "subagent" for inputs the daemon enqueued itself.
func (t *Turn) Source() string {
	if s := t.Metadata["source"]; s != "" {
		return s
	}
	return SourceUser
}

// FromUser reports a turn whose input the user typed. Only those are the
// user's to see as queued prompts, edit, remove or send now.
func (t *Turn) FromUser() bool { return t.Source() == SourceUser }

// ItemOrigin is the turn that says where a user_message came from: its
// own turn, or, for a queued input a running turn took at a tool round
// or at its start ("delivered": "mid_turn", "queued_turn_id"), the
// queued turn it came from. nil when that turn is not known.
func (s *Session) ItemOrigin(it *Item) *Turn {
	var c struct {
		Delivered    string `json:"delivered"`
		Steered      bool   `json:"steered"`
		QueuedTurnID string `json:"queued_turn_id"`
	}
	_ = json.Unmarshal(it.Content, &c)
	if c.Delivered == "" && !c.Steered {
		return s.Turn(it.TurnID)
	}
	if c.QueuedTurnID != "" && c.QueuedTurnID != it.TurnID {
		return s.Turn(c.QueuedTurnID)
	}
	return nil
}

// ItemFromUser reports whether a user_message is the user's input: not a
// notice the daemon delivered (by its own turn, its queued turn, or the
// "source" a task notification taken into a running turn carries).
func (s *Session) ItemFromUser(it *Item) bool {
	var c struct {
		Source string `json:"source"`
	}
	_ = json.Unmarshal(it.Content, &c)
	if c.Source != "" && c.Source != SourceUser {
		return false
	}
	if t := s.ItemOrigin(it); t != nil {
		return t.FromUser()
	}
	return true
}

// noteSource records the source an event payload carries when the turn
// itself came without metadata.
func (t *Turn) noteSource(src string) {
	if src == "" || t.Metadata["source"] != "" {
		return
	}
	if t.Metadata == nil {
		t.Metadata = map[string]string{}
	}
	t.Metadata["source"] = src
}

// Item is the daemon's conversation Item DTO.
type Item struct {
	ID        string          `json:"id"`
	SessionID string          `json:"session_id"`
	TurnID    string          `json:"turn_id"`
	Type      string          `json:"type"`
	Content   json.RawMessage `json:"content"`
	Seq       int64           `json:"seq"`
	CreatedAt time.Time       `json:"created_at"`

	// Rev changes whenever anything that affects the item's rendering
	// changes (its content, its tool result, live output, approval).
	Rev int64 `json:"-"`
	// Missing marks a stub whose content could not be fetched.
	Missing bool `json:"-"`
	// Display replaces an assistant message's text on screen (a
	// MessageDisplay hook's displayContent; hook.message_display). The
	// stored text, copies and the model keep the original.
	Display *string `json:"-"`

	// dec is the decoded content (decoded.go, PERF-TUI-10).
	dec *itemDecoded
}

// Approval is the daemon's Approval DTO, including the contract fields
// (input, call_id, summary, kind) that newer daemons add; older daemons
// leave them empty.
type Approval struct {
	ID             string          `json:"id"`
	SessionID      string          `json:"session_id"`
	TurnID         string          `json:"turn_id"`
	Tool           string          `json:"tool"`
	Operation      string          `json:"operation"`
	Resource       string          `json:"resource"`
	State          string          `json:"state"`
	RequestedBy    string          `json:"requested_by"`
	ResolvedBy     string          `json:"resolved_by,omitempty"`
	ResolutionNote string          `json:"resolution_note,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	ResolvedAt     *time.Time      `json:"resolved_at,omitempty"`
	ExpiresAt      time.Time       `json:"expires_at"`
	Input          json.RawMessage `json:"input,omitempty"`
	CallID         string          `json:"call_id,omitempty"`
	Summary        string          `json:"summary,omitempty"`
	Kind           string          `json:"kind,omitempty"`
	Scopes         []string        `json:"scopes,omitempty"` // grant scopes offered (contract D2)
	ApprovalPrompt                 // prompt context (docs/protocol/permissions.md)
}

// Pending reports an undecided approval.
func (a *Approval) Pending() bool { return a != nil && a.State == ApprovalPending }

// Worker is the daemon's Worker DTO.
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

// Usage is token usage. Known is false until the daemon reports usage;
// views must omit (never show 0 for) unknown usage (plan D19, ARCH-04).
type Usage struct {
	Known      bool
	Input      int64
	Output     int64
	CacheRead  int64
	CacheWrite int64
	Calls      int
	DurationMs int64
	LastInput  int64 // input tokens of the most recent model call (context fill)
	// LastCall* are the most recent model call's own tokens.
	LastCallInput, LastCallOutput, LastCallCacheRead, LastCallCacheWrite int64
	LastModel                                                            string
	LastProvide                                                          string
}

// Add accumulates one usage record.
func (u *Usage) Add(r UsageRecord) {
	u.Known = true
	u.Input += r.InputTokens
	u.Output += r.OutputTokens
	u.CacheRead += r.CacheReadTokens
	u.CacheWrite += r.CacheWriteTokens
	u.DurationMs += r.DurationMs
	u.Calls++
	if r.Purpose == UsagePurposeAutoMode {
		// A classifier call says nothing about the conversation's last
		// call (its context size, its model).
		return
	}
	u.LastInput = r.InputTokens + r.CacheReadTokens + r.CacheWriteTokens
	u.LastCallInput, u.LastCallOutput = r.InputTokens, r.OutputTokens
	u.LastCallCacheRead, u.LastCallCacheWrite = r.CacheReadTokens, r.CacheWriteTokens
	if r.Model != "" {
		u.LastModel = r.Model
	}
	if r.Provider != "" {
		u.LastProvide = r.Provider
	}
}

// UsageRecord is the usage.recorded payload (contract D10/D19).
type UsageRecord struct {
	TurnID           string `json:"turn_id"`
	Iteration        int    `json:"iteration,omitempty"`
	Provider         string `json:"provider,omitempty"`
	Model            string `json:"model,omitempty"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	DurationMs       int64  `json:"duration_ms"`
	// Purpose marks a call that is not one of the conversation:
	// "compaction", or "auto_mode" for the auto mode classifier.
	Purpose string `json:"purpose,omitempty"`
}

// UsagePurposeAutoMode is the purpose of an auto mode classifier call.
const UsagePurposeAutoMode = "auto_mode"

// ToolState is the live state of one tool call (keyed by call id).
type ToolState struct {
	CallID     string
	Running    bool
	StartedAt  time.Time // server time (event occurred_at)
	EndedAt    time.Time
	Failed     bool
	DurationMs int64
	Tail       string // live output from tool.output (ephemeral, capped)
	TailLost   bool   // output arrived while disconnected (honesty marker)
	ApprovalID string
	// Preview is what the call would do, from tool.preview (Edit:
	// {"edit": {path, hunks}}). Ephemeral: the durable copy is the
	// result's "edit".
	Preview json.RawMessage
	// ModelItem is the item id of the model call that made this tool
	// call (tool.started item_id), "" when unknown.
	ModelItem string
	// TimeoutMs, Cwd and Description come with a shell call's
	// tool.output events (docs/protocol/shell.md).
	TimeoutMs   int64
	Cwd         string
	Description string
	// Full is the call's whole output, fetched from the daemon's artifact
	// when the result item holds only the model-visible excerpt
	// (REND-07). FullState says how far the fetch is; FullErr why it
	// failed; FullCut that the client stopped at its own size cap.
	Full      string
	FullState FullState
	FullErr   string
	FullCut   bool
}

// FullState is the state of a call's full-output fetch.
type FullState uint8

const (
	FullNone FullState = iota
	FullLoading
	FullLoaded
	FullFailed
)

// Retry is a model call the daemon is about to try again
// (provider.retrying).
type Retry struct {
	Attempt, Max int
	Delay        time.Duration
	Kind, Error  string
	At           time.Time // server time of the event
}

// TailCap bounds the live output kept per tool call.
const TailCap = 16 << 10

// Stream is the ephemeral streaming overlay for one turn.
type Stream struct {
	TurnID string
	Text   string // assistant text streamed since the last durable assistant item
	// TextItem is the item id of the model call whose deltas Text ends
	// with (message.delta item_id: the id its assistant_message will
	// have). Durable items of an earlier model call can arrive after the
	// next call's deltas (durable events wait for their records); they
	// must not wipe text they do not hold. Empty for daemons that send no
	// item_id.
	TextItem      string
	Thinking      string    // reasoning text streamed (agent.thinking / kind=thinking)
	ThinkingStart time.Time // first reasoning delta (local receive time)
	ThinkingEnd   time.Time // first non-thinking activity after reasoning
	// ThinkingItem is the item id of the model call the reasoning opens
	// (agent.thinking item_id): it goes before that call's items, also
	// when they arrive before the reasoning is drawn. Empty when the call
	// had text before the reasoning, or for daemons that send no item_id.
	ThinkingItem string
	Phase        string // "thinking" | "tool_call" | "awaiting_approval" | "" (from agent.progress)
	Tool         string // tool named by the latest progress event
	// Attempt and Limit come with the phase "output_limit_recovery": the
	// continuation number of a response cut at the output limit.
	Attempt, Limit int
	LastActivity   time.Time // last delta/progress/output (stall detection)
	Rev            int64
	// EstTokens is the daemon's estimate of the output of the model call
	// streaming now (usage.estimated); usage.recorded replaces it.
	EstTokens int64
	// Retry is set while the daemon waits to retry a model call; output
	// of the next attempt clears it.
	Retry *Retry
}

// ConnState is the daemon connection state as seen by daemonlink.
type ConnState uint8

const (
	ConnConnecting ConnState = iota
	ConnConnected
	ConnReconnecting
	ConnClosed
)

func (c ConnState) String() string {
	switch c {
	case ConnConnected:
		return "connected"
	case ConnReconnecting:
		return "reconnecting"
	case ConnClosed:
		return "closed"
	}
	return "connecting"
}

// Conn describes the connection for the footer warning row.
type Conn struct {
	State   ConnState
	Err     string
	RetryAt time.Time // when the next reconnect attempt starts
	Attempt int
	Since   time.Time // when the connection was lost (gap marker)
}

// ---- item content accessors ----

// Text returns the text of user, assistant and system items.
func (it *Item) Text() string {
	var c struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(it.Content, &c)
	if it.Type == ItemUser {
		// A person reads pasted text without its <pasted_content> tags.
		return ccprompt.UntagPastes(c.Text)
	}
	return c.Text
}

// PromptImage is an image a prompt was sent with: N is the number of
// its `[Image #N]` chip, Path the file the daemon saved it to ("" when
// not saved).
type PromptImage struct {
	N    int
	Path string
	// Error: why the model got a text instead of the picture (daemon
	// feature image_errors).
	Error string
}

var promptImageChip = regexp.MustCompile(`\[Image #(\d+)\]`)

// PromptImages returns the images of a user item. The images are in the
// order of the prompt's `[Image #N]` chips; an image without a chip is
// numbered by its place.
func (it *Item) PromptImages() []PromptImage {
	if it.Type != ItemUser {
		return nil
	}
	var c struct {
		Text   string `json:"text"`
		Images []struct {
			Path  string `json:"path"`
			Error string `json:"error"`
		} `json:"images"`
	}
	if json.Unmarshal(it.Content, &c) != nil || len(c.Images) == 0 {
		return nil
	}
	ms := promptImageChip.FindAllStringSubmatch(c.Text, -1)
	out := make([]PromptImage, len(c.Images))
	for i, im := range c.Images {
		out[i] = PromptImage{N: i + 1, Path: im.Path, Error: im.Error}
		if i < len(ms) {
			if v, err := strconv.Atoi(ms[i][1]); err == nil {
				out[i].N = v
			}
		}
	}
	return out
}

// ReasoningText returns a reasoning item's summary text.
func (it *Item) ReasoningText() string {
	var c struct {
		Summary string `json:"summary"`
		Text    string `json:"text"`
	}
	_ = json.Unmarshal(it.Content, &c)
	if c.Summary != "" {
		return c.Summary
	}
	return c.Text
}

// ToolCall decodes a tool_call item (its CallInfo record). A call
// stored by sxh 0.1.34 or earlier under a snake_case tool name comes back
// under today's name with today's input fields, so that old sessions
// render as new ones.
func (it *Item) ToolCall() (callID, name string, args json.RawMessage) {
	c := it.CallInfo()
	return c.CallID, c.Name, c.Args
}

// ToolResult decodes a tool_result item (its ResultInfo record). Today's
// daemon nests the output as {output:{output,is_error}}; newer daemons
// store a string (contract D22). Both are accepted.
func (it *Item) ToolResult() (callID, output string, isError bool) {
	r := it.ResultInfo()
	return r.CallID, r.Output, r.IsError
}

func decodeOutput(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, false
	}
	var nested struct {
		Output  json.RawMessage `json:"output"`
		IsError bool            `json:"is_error"`
	}
	if json.Unmarshal(raw, &nested) == nil && len(nested.Output) > 0 {
		out, e := decodeOutput(nested.Output)
		return out, nested.IsError || e
	}
	return strings.TrimSpace(string(raw)), false
}
