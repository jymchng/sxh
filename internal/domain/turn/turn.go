package turn

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// Status enumerates the turn lifecycle states.
type Status string

const (
	Pending Status = "PENDING"
	// Queued turns wait behind the session's active turn; their input is
	// not part of the conversation until they start (no user_message item
	// is written for a QUEUED turn).
	Queued             Status = "QUEUED"
	Running            Status = "RUNNING"
	WaitingForApproval Status = "WAITING_FOR_APPROVAL"
	Completed          Status = "COMPLETED"
	Failed             Status = "FAILED"
	Cancelled          Status = "CANCELLED"
	// Interrupted marks a turn whose execution was lost (daemon shutdown
	// or crash). It never blocks the session: a new turn may start and the
	// interrupted turn can still be cancelled (-> CANCELLED).
	Interrupted Status = "INTERRUPTED"
)

func (s Status) String() string { return string(s) }

// Terminal reports whether the turn reached a final state.
func (s Status) Terminal() bool {
	return s == Completed || s == Failed || s == Cancelled
}

// Active reports whether the turn occupies its session's single execution
// slot (a new turn must queue or be rejected while one is active).
// QUEUED and INTERRUPTED turns are not active.
func (s Status) Active() bool {
	return s == Pending || s == Running || s == WaitingForApproval
}

var transitions = map[Status][]Status{
	Pending:            {Queued, Running, Failed, Cancelled},
	Queued:             {Running, Failed, Cancelled},
	Running:            {WaitingForApproval, Completed, Failed, Cancelled, Interrupted},
	WaitingForApproval: {Running, Failed, Cancelled, Interrupted},
	Interrupted:        {Running, Failed, Cancelled},
	Completed:          {},
	Failed:             {},
	Cancelled:          {},
}

// CanTransition reports whether from may move directly to to.
func CanTransition(from, to Status) bool {
	for _, t := range transitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// TransitionsFrom lists the allowed successors of from (for docs/tests).
func TransitionsFrom(from Status) []Status {
	out := make([]Status, len(transitions[from]))
	copy(out, transitions[from])
	return out
}

// Turn metadata keys and kinds. A turn without a kind is an ordinary
// agent turn: its input becomes a user_message and the agent loop runs.
// Other kinds (compaction, ...) are executed by the runner registered for
// them and contribute no user_message.
const (
	MetaKind   = "kind"
	MetaSource = "source"
	// MetaPermissionMode is the permission mode the turn started in.
	MetaPermissionMode = "permission_mode"

	KindAgent      = ""
	KindCompaction = "compaction"
)

// Metadata of a turn that runs a custom command, a skill or an MCP
// prompt the user typed as "/name args" (turn.submit {command}): the
// turn's Input is that line, MetaCommandName and MetaCommandArgs are its
// parts, and MetaCommandPrompt holds the command's expanded prompt from
// submission until the turn starts, when it becomes a context item
// (source "command") after the user_message. The prompt is never part
// of the public Turn.
// MetaInputBlocks holds a turn's input as several text blocks (a JSON
// array of strings; turn.submit with an array input, workflow agents):
// Input is the blocks joined by a blank line, and the model gets one
// text block each, in one user message.
const MetaInputBlocks = "input_blocks"

// MetaInputImages holds the images sent with a turn's input (a JSON
// array of {media_type, data}; turn.submit with image blocks) from
// submission until the turn starts, when they become the "images" of
// its user_message item. Like the expanded prompt of a command turn,
// they are never part of the public Turn.
const MetaInputImages = "input_images"

// InputImage is one image of a turn's input: MediaType image/png,
// image/jpeg, image/gif or image/webp, Data base64.
type InputImage struct {
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
	// Path is the file the daemon saved the image to when its turn
	// started, so tools and subagents can open it (Claude Code 2.1.347,
	// D347-24); empty when it could not be saved.
	Path string `json:"path,omitempty"`
	// Error says why the model gets no picture (Claude Code 2.1.354,
	// D354-64: a damaged file, which the API would refuse with the whole
	// request, now and in every later one): a text with it stands in the
	// picture's place. Data holds the file's bytes until they are saved.
	Error string `json:"error,omitempty"`
}

// InputImages returns the images of a turn's input (nil for none).
func (t *Turn) InputImages() []InputImage {
	if t == nil || t.Metadata == nil || t.Metadata[MetaInputImages] == "" {
		return nil
	}
	var out []InputImage
	if json.Unmarshal([]byte(t.Metadata[MetaInputImages]), &out) != nil {
		return nil
	}
	return out
}

// InputBlocks returns the text blocks of a turn's input (nil for a plain
// input).
func (t *Turn) InputBlocks() []string {
	if t == nil || t.Metadata == nil || t.Metadata[MetaInputBlocks] == "" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(t.Metadata[MetaInputBlocks]), &out) != nil {
		return nil
	}
	return out
}

const (
	MetaCommandName   = "command_name"
	MetaCommandArgs   = "command_args"
	MetaCommandPrompt = "command_prompt"
	// MetaCommandStacked holds the commands stacked after the first one
	// ("/a /b text"), a JSON list of {name, prompt}, from the submission
	// until the turn starts. Hidden like MetaCommandPrompt.
	MetaCommandStacked = "command_stacked"
	// MetaCommandAllowedTools lists the command's allowedTools rules
	// (Claude Code's command_permissions), one per line: while the
	// turn runs they allow matching calls of the turn and of the
	// subagents it starts.
	MetaCommandAllowedTools = "command_allowed_tools"
	// MetaCommandTrustedTools lists, one per line, those of
	// MetaCommandAllowedTools that the daemon itself found in the
	// allowed-tools of the command, where the command comes from a
	// source that keeps its grants under the managed setting
	// allowManagedPermissionRulesOnly (the managed folder, bundled and
	// built-in commands, managed or official plugins). The daemon sets
	// it when the turn is submitted and never takes it from a client.
	// A turn without it (one recorded before the key existed, or whose
	// rules came from the client alone) grants nothing under that
	// setting.
	MetaCommandTrustedTools = "command_trusted_tools"
	// MetaCommandNotice is what the user is told about the run, shown
	// under the command line and never sent to the model (/code-review
	// reusing the level typed last).
	MetaCommandNotice = "command_notice"
)

// CommandAllowedTools returns the command's allowedTools rules.
func (t *Turn) CommandAllowedTools() []string {
	if t == nil || t.Metadata[MetaCommandAllowedTools] == "" {
		return nil
	}
	return strings.Split(t.Metadata[MetaCommandAllowedTools], "\n")
}

// CommandTrustedTools returns those of the command's allowedTools rules
// that hold under allowManagedPermissionRulesOnly
// (MetaCommandTrustedTools).
func (t *Turn) CommandTrustedTools() []string {
	if t == nil || t.Metadata[MetaCommandTrustedTools] == "" {
		return nil
	}
	return strings.Split(t.Metadata[MetaCommandTrustedTools], "\n")
}

// Command reports the command a turn runs (ok false for a plain prompt).
func (t *Turn) Command() (name, args string, ok bool) {
	if t == nil || t.Metadata == nil || t.Metadata[MetaCommandName] == "" {
		return "", "", false
	}
	return t.Metadata[MetaCommandName], t.Metadata[MetaCommandArgs], true
}

// PublicMetadata is the metadata shown to clients: everything but the
// expanded prompt of a command turn and the images of the input.
func (t *Turn) PublicMetadata() map[string]string {
	if t == nil {
		return nil
	}
	_, prompt := t.Metadata[MetaCommandPrompt]
	_, images := t.Metadata[MetaInputImages]
	_, stacked := t.Metadata[MetaCommandStacked]
	if !prompt && !images && !stacked {
		return t.Metadata
	}
	out := make(map[string]string, len(t.Metadata))
	for k, v := range t.Metadata {
		if k != MetaCommandPrompt && k != MetaInputImages && k != MetaCommandStacked {
			out[k] = v
		}
	}
	return out
}

// Kind returns the turn kind (KindAgent for ordinary turns).
func (t *Turn) Kind() string {
	if t == nil || t.Metadata == nil {
		return KindAgent
	}
	return t.Metadata[MetaKind]
}

// Turn is the durable turn aggregate.
type Turn struct {
	ID          string
	SessionID   string
	Input       string
	Status      Status
	Result      string
	Error       string
	ExecutionID string
	StartedAt   *time.Time
	CompletedAt *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Metadata    map[string]string
}

// New creates a PENDING turn for the given session.
func New(sessionID, input string) *Turn {
	now := time.Now().UTC()
	return &Turn{
		ID:        domain.NewTurnID(),
		SessionID: sessionID,
		Input:     input,
		Status:    Pending,
		Metadata:  map[string]string{},
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// Validate checks identifier and field sanity.
func (t *Turn) Validate() error {
	if err := domain.ValidID(domain.PrefixTurn, t.ID); err != nil {
		return err
	}
	if err := domain.ValidID(domain.PrefixSession, t.SessionID); err != nil {
		return err
	}
	if strings.TrimSpace(t.Input) == "" {
		return fmt.Errorf("turn: input is required")
	}
	return nil
}

// Transition moves the turn to to, enforcing the state machine and
// maintaining the start/completion timestamps.
func (t *Turn) Transition(to Status) error {
	if !CanTransition(t.Status, to) {
		return fmt.Errorf("turn: invalid transition %s -> %s", t.Status, to)
	}
	now := time.Now().UTC()
	if to == Running && t.StartedAt == nil {
		st := now
		t.StartedAt = &st
	}
	if to.Terminal() {
		ct := now
		t.CompletedAt = &ct
	}
	t.Status = to
	t.UpdatedAt = now
	return nil
}

// ParseStatus converts a protocol string into a Status.
func ParseStatus(s string) (Status, error) {
	switch Status(s) {
	case Pending, Queued, Running, WaitingForApproval, Completed, Failed, Cancelled, Interrupted:
		return Status(s), nil
	}
	return "", fmt.Errorf("turn: unknown status %q", s)
}
