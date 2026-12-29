// Package daemonlink is sxh's only connection to sxh-daemon (design §7.3,
// §7.4). It wraps pkg/client with what the SDK lacks today: a race-free
// attach snapshot, sequence-gap detection with events.replay backfill,
// reconnect with backoff that re-attaches with the same client id and
// role and resubscribes from the last cursor, item/turn enrichment so the
// state reducer stays pure, ~16 ms delta coalescing before p.Send, a
// capability probe that drives UI feature gates, and RPC commands that
// return tea.Msgs carrying the daemon's error text.
//
// Only app and cmd/sxh import this package. Wire JSON is decoded into
// the state package's records (plan A4); internal/protocol/dto is never
// imported.
package daemonlink

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Role is an attachment role.
type Role string

const (
	RoleObserver   Role = "observer"
	RoleController Role = "controller"
	RoleApprover   Role = "approver"
	RoleAdmin      Role = "admin"
)

// CanSubmit reports whether the role may submit/cancel turns.
func (r Role) CanSubmit() bool { return r == RoleController || r == RoleApprover || r == RoleAdmin }

// CanApprove reports whether the role may decide approvals.
func (r Role) CanApprove() bool { return r == RoleApprover || r == RoleAdmin }

// Sender delivers messages to the bubbletea program (*tea.Program).
type Sender interface{ Send(tea.Msg) }

// SenderFunc adapts a function to Sender (tests).
type SenderFunc func(tea.Msg)

// Send calls f.
func (f SenderFunc) Send(m tea.Msg) { f(m) }

// Health is the runtime.health result.
type Health struct {
	Status   string `json:"status"`
	Version  string `json:"version"`
	UptimeMs int64  `json:"uptime_ms"`
	// BuildID and Executable name the binary the daemon runs (OWN-101;
	// absent from older daemons): version.BuildID and its path.
	BuildID    string `json:"build_id,omitempty"`
	Executable string `json:"executable,omitempty"`
}

// SessionFilter selects sessions for Sessions.
type SessionFilter struct {
	Status string
	Limit  int
}

// Decision is an approval decision.
type Decision struct {
	Approve bool
	Note    string
	Scope   string // "" | "once" | "session" | "workspace" (sent only when the daemon advertises grants)
	// Deny names a deny option the approval offers (deny_options), sent
	// as a true parameter of permission.deny ("block_outside_reads").
	Deny string
}

// SubmitOptions are turn.submit extras.
type SubmitOptions struct {
	IdempotencyKey string
	Queue          bool // turn.submit{queue:true}; only when Capabilities.Gate(GateTurnQueue)
	// Effort is a per-turn effort override (turn.submit{effort}); only
	// when the daemon advertises it (GateTurnEffort).
	Effort string
	// Delivery "turn_end" keeps a queued prompt out of mid-turn delivery
	// (a prompt a slash command produced); only when the daemon
	// advertises GateQueueMidTurn.
	Delivery string
	// Command makes this a command turn (turn.submit{command}): the
	// input is the line the user typed, "/name args", and Prompt is the
	// command's expanded prompt, which only the model gets. Only when
	// the daemon advertises command_invocation.
	Command *SubmitCommand
	// IgnoreWorkflowKeyword sends turn.submit workflow_keyword_ignored
	// (alt+w on a prompt with "ultracode"); only when the daemon
	// advertises workflow_keyword_ignore.
	IgnoreWorkflowKeyword bool
	// Images are the prompt's pasted images (turn.submit image blocks);
	// only when the daemon advertises image_input. Each is sent first
	// with input.image.upload, in chunks.
	Images []SubmitImage
	// IDESelection is the connected editor's selection shown with the
	// prompt (turn.submit ide_selection); only when the daemon
	// advertises ide_selection.
	IDESelection *IDESelection
	// UnknownCommand: the prompt starts with a slash command the client
	// has no command for (turn.submit unknown_command); only when the
	// daemon advertises unknown_command.
	UnknownCommand *UnknownCommand
	// MaxTurns is print mode's --max-turns (turn.submit max_turns): the
	// daemon ends the turn in place of the model request after that
	// many responses; only when the daemon advertises turn_max_turns.
	MaxTurns float64
}

// UnknownCommand is turn.submit's unknown_command: the command's name
// and the commands the client lists for the session.
type UnknownCommand struct {
	Name      string   `json:"name"`
	Available []string `json:"available"`
}

// IDESelection is an editor selection sent with a prompt: with text,
// the selected lines; without, the file open in the editor.
type IDESelection struct {
	FilePath  string `json:"file_path"`
	Text      string `json:"text,omitempty"`
	LineStart int    `json:"line_start,omitempty"`
	LineCount int    `json:"line_count,omitempty"`
	IDEName   string `json:"ide_name,omitempty"`
}

// SubmitImage is one image of a prompt: its bytes as read.
type SubmitImage struct {
	MediaType string
	Data      []byte
}

// SubmitCommand is the command of a command turn.
type SubmitCommand struct {
	Name   string `json:"name"`
	Args   string `json:"args,omitempty"`
	Prompt string `json:"prompt"`
	// AllowedTools: the command's allowedTools rules (daemon feature
	// command_allowed_tools).
	AllowedTools []string `json:"allowed_tools,omitempty"`
	// Notice is shown under the command line (commands.render notice).
	Notice string `json:"notice,omitempty"`
	// Stacked: the commands that followed this one at the start of the
	// message ("/a /b text"; daemon feature command_stack). Args is then
	// the trailing text.
	Stacked []StackedCommand `json:"stacked,omitempty"`
}

// Link is the daemon adapter the app codes against; FakeLink implements it
// for tests.
type Link interface {
	ClientID() string
	Capabilities(ctx context.Context) (Capabilities, error)
	Health(ctx context.Context) (Health, error)
	Sessions(ctx context.Context, f SessionFilter) ([]state.SessionInfo, error)
	Session(ctx context.Context, id string) (state.SessionInfo, error)
	CreateSession(ctx context.Context, name, workspace, idemKey string) (state.SessionInfo, error)
	// Attach attaches with role and loads a race-free snapshot: the event
	// cursor is captured before the records are read.
	Attach(ctx context.Context, sessionID string, role Role) (state.Snapshot, error)
	Detach(ctx context.Context, sessionID string) error
	// Stream delivers EventsMsg/ConnMsg/GapMsg to out until ctx ends. It
	// owns reconnects: on a lost connection it redials with backoff,
	// re-attaches with the same client id and role, backfills from the
	// last applied sequence and resumes live delivery.
	Stream(ctx context.Context, sessionID string, after int64, out Sender) error
	Submit(ctx context.Context, sessionID, input string, o SubmitOptions) (state.Turn, error)
	Cancel(ctx context.Context, sessionID, turnID string) error
	Decide(ctx context.Context, approvalID string, d Decision) (state.Approval, error)
	Approval(ctx context.Context, approvalID string) (state.Approval, error)
	Workers(ctx context.Context) ([]state.Worker, error)
	CancelWorker(ctx context.Context, executionID string) error
	// Configure changes session config (session.configure; gated on
	// GateSessionConfigure).
	Configure(ctx context.Context, sessionID string, changes map[string]any) (state.SessionInfo, error)
	// Call is the escape hatch for RPCs later features add before they get
	// a typed method here.
	Call(ctx context.Context, method string, params any, result any) error
	Close() error
}

// ---- messages delivered to the program ----

// EventsMsg is a batch of events for one session, in sequence order, with
// streaming deltas coalesced. Replay marks backfilled history (the app
// suppresses animations and new-message counting for it).
type EventsMsg struct {
	SessionID string
	Events    []state.Event
	Replay    bool
}

// ConnMsg reports a connection state change.
type ConnMsg struct {
	SessionID string
	State     state.ConnState
	Err       error
	RetryIn   time.Duration
	Attempt   int
	// Resumed marks a ConnConnected after a connection loss that was
	// repaired within the quiet window (a daemon restart): the UI showed
	// nothing and shows nothing now, but may re-read feature state.
	Resumed bool
}

// GapMsg reports durable events that could not be backfilled.
type GapMsg struct {
	SessionID string
	After     int64
	Got       int64
	Err       error
}

// RPCResultMsg is the result of an RPC command (Op names it, e.g.
// "turn.submit"). Err carries the daemon's error text.
type RPCResultMsg struct {
	Op    string
	Err   error
	Value any
	Tag   string // caller-chosen correlation (e.g. an approval id)
}

// ---- errors ----

// ErrDisconnected is returned by RPCs while the connection is down.
var ErrDisconnected = errors.New("sxh-daemon connection lost")

// AlreadyDecidedError means another client decided the approval first
// (daemon code -32002). It is not a failure: the UI shows who decided.
type AlreadyDecidedError struct {
	Approval state.Approval
}

func (e *AlreadyDecidedError) Error() string {
	who := e.Approval.ResolvedBy
	if who == "" {
		who = "another client"
	}
	return fmt.Sprintf("%s by %s", decidedWord(e.Approval.State), who)
}

func decidedWord(st string) string {
	switch st {
	case state.ApprovalApproved:
		return "Approved"
	case state.ApprovalDenied:
		return "Denied"
	case state.ApprovalExpired:
		return "Expired"
	case state.ApprovalCancelled:
		return "Cancelled"
	}
	return "Decided"
}

// RPCError is a daemon error with its JSON-RPC code; Error() is the
// daemon's own message so the UI can show it verbatim.
type RPCError struct {
	Method  string
	Code    int
	Message string
	// Data is the error's structured data (for example a refusal
	// {reason, detail}); nil when the daemon sent none.
	Data any
}

func (e *RPCError) Error() string {
	// An internal error's message is the bare "internal error"; its data
	// carries the cause (a provider's refusal, a failed read), which is
	// what the user needs to see.
	if d, ok := e.Data.(string); ok && e.Code == CodeInternal && strings.TrimSpace(d) != "" && d != e.Message {
		return e.Message + ": " + strings.TrimSpace(d)
	}
	return e.Message
}

// JSON-RPC application codes (docs/protocol.md).
const (
	CodeUnauthorized   = -32000
	CodeNotFound       = -32001
	CodeConflict       = -32002
	CodeTimeout        = -32003
	CodeDenied         = -32004
	CodeUnavailable    = -32005
	CodeMethodNotFound = -32601
	CodeInternal       = -32603
)

// IsCode reports whether err is an RPCError with code.
func IsCode(err error, code int) bool {
	var re *RPCError
	return errors.As(err, &re) && re.Code == code
}

// StackedCommand is one more command of a command turn.
type StackedCommand struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
}
