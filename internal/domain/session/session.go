package session

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// Status enumerates the session lifecycle states.
type Status string

const (
	Created     Status = "CREATED"
	Active      Status = "ACTIVE"
	Idle        Status = "IDLE"
	Paused      Status = "PAUSED"
	Interrupted Status = "INTERRUPTED"
	Completed   Status = "COMPLETED"
	Failed      Status = "FAILED"
	Archived    Status = "ARCHIVED"
)

func (s Status) String() string { return string(s) }

// Terminal reports whether no further transitions are possible.
func (s Status) Terminal() bool { return s == Archived }

// Closed reports a session that ended for good (session.terminate:
// COMPLETED; or FAILED): it takes no further turns.
func (s *Session) Closed() bool { return s.Status == Completed || s.Status == Failed }

// Running reports whether work can be submitted in this state.
func (s Status) Running() bool { return s == Active || s == Idle }

var transitions = map[Status][]Status{
	Created:     {Active, Failed, Archived},
	Active:      {Idle, Paused, Interrupted, Completed, Failed, Archived},
	Idle:        {Active, Paused, Completed, Failed, Archived},
	Paused:      {Active, Idle, Interrupted, Failed, Archived}, // resume -> IDLE when no turn is bound
	Interrupted: {Active, Failed, Archived},
	Completed:   {Archived},
	Failed:      {Archived},
	Archived:    {},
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

// Kind classifies a session's lineage.
type Kind string

const (
	// KindPrimary is a user-created session (the default).
	KindPrimary Kind = "primary"
	// KindFork is a session forked from another session's history.
	KindFork Kind = "fork"
	// KindSubagent is a child session driven by a parent's tool call.
	KindSubagent Kind = "subagent"
)

// ParseKind converts a protocol string into a Kind.
func ParseKind(s string) (Kind, error) {
	switch Kind(s) {
	case KindPrimary, KindFork, KindSubagent:
		return Kind(s), nil
	}
	return "", fmt.Errorf("session: unknown kind %q", s)
}

// Lineage links a session to the session/turn/call it derives from. All
// fields are empty for primary sessions.
type Lineage struct {
	Kind             Kind
	ParentSessionID  string
	ParentTurnID     string
	ParentCallID     string
	ForkedFromTurnID string
}

// MetaNameSource is the session metadata key recording where the name
// came from: NameSourceUser once session.update set it (a rename); absent
// for the name given at creation, which clients treat as a derived label.
const (
	MetaNameSource = "name_source"
	NameSourceUser = "user"
	// MetaHubHolder marks ("1") a session a client created only to hold
	// an agent hub (`sxh agents`): session.overview reports it as
	// hub_holder and hubs do not list it, as Claude Code's agents view
	// has no session of its own.
	MetaHubHolder = "hub_holder"
	// MetaClearedTo names the session a /clear replaced this one with
	// (session.create {cleared_from}), MetaClearedAt when (RFC 3339):
	// hubs do not list the old session while it has no newer turn, as
	// Claude Code's /clear keeps one row (session.overview cleared).
	// MetaClearedFrom, on the new session, names the old one.
	MetaClearedTo   = "cleared_to"
	MetaClearedAt   = "cleared_at"
	MetaClearedFrom = "cleared_from"
	// MetaPeerSeed, on a session a /clear started, is the id of the
	// first session of its chain of /clears: the derived name other
	// sessions message it by stays the one it had before the /clear, as
	// in Claude Code, where the name belongs to the running process.
	MetaPeerSeed = "peer_seed"
	// MetaHubRemovedAt is when (RFC 3339, the daemon's clock) the user
	// removed the session they were attached to from an agents view
	// (Ctrl+X twice, as Claude Code 2.1.341 removes its job): hubs do not
	// list it while it has no newer turn, and it stays resumable
	// (session.overview removed).
	MetaHubRemovedAt = "hub_removed_at"
	// MetaHubCommands holds the slash commands a user typed as replies
	// to the session from an agents view (a JSON array of lines, oldest
	// first; "" when none). Claude Code's background session runs such
	// a command in its own hidden terminal, where a panel command
	// leaves it waiting ("dialog open"); sxh's commands run in a
	// client, so they wait here for the next client that opens the
	// session, which runs them, and the session needs input meanwhile
	// (session.overview pending_command).
	MetaHubCommands = "hub_commands"
	// NameSourceAuto: the daemon generated the name with the model
	// (feature session_auto_name), as Claude Code titles a session.
	NameSourceAuto = "auto"
	// MetaShellJob marks ("1") a session created for one shell job
	// (session.shell {async, job}; Claude Code's `!` job of the agents
	// view): session.overview reports it as shell_job.
	MetaShellJob = "shell_job"
	// MetaStartError is set by `sxh --bg` when the command line has an
	// option the session program refuses (owner decision OWN-050): as in
	// Claude Code, the background session is created and failed before
	// it started, with the detail `exit 1 before init — error: unknown
	// option '<flag>'`. MetaStartPrompt keeps the prompt it was given.
	// While the session has run nothing, session.overview reports it as
	// failed with start_error, and its jobs/<short>/state.json says
	// failed (feature session_start_error).
	MetaStartError  = "start_error"
	MetaStartPrompt = "start_prompt"
	// MetaStoppedTurn names the turn the user stopped from an agents view
	// (turn.cancel {stop: true}, Claude Code's Ctrl+X on a working row):
	// the session is "stopped" until it runs another turn, where a plain
	// interrupt (Esc) leaves it in the state it had (feature
	// overview_working).
	MetaStoppedTurn = "stopped_turn"
	// MetaEndedByModel is when the model ended the conversation with
	// EndConversation (RFC 3339): no request is sent for the session
	// after it (application/endconversation.go).
	MetaEndedByModel = "ended_by_model"
)

// Named reports whether the session's name is a real one: set by the
// user or generated for it. The name given at creation is a placeholder.
func Named(metadata map[string]string) bool {
	src := metadata[MetaNameSource]
	return src == NameSourceUser || src == NameSourceAuto
}

// Session is the durable session aggregate. Mutation happens only through
// Transition, which enforces the state machine and bumps the optimistic
// concurrency version.
type Session struct {
	ID            string
	Name          string
	WorkspacePath string
	Status        Status
	CurrentTurnID string
	Config        map[string]string
	Metadata      map[string]string
	Version       int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
	// Lineage is immutable after creation.
	Lineage
}

// New creates a primary session in the CREATED state.
func New(name, workspacePath string) *Session {
	now := time.Now().UTC()
	return &Session{
		ID:            domain.NewSessionID(),
		Name:          name,
		WorkspacePath: workspacePath,
		Status:        Created,
		Config:        map[string]string{},
		Metadata:      map[string]string{},
		Version:       1,
		CreatedAt:     now,
		UpdatedAt:     now,
		Lineage:       Lineage{Kind: KindPrimary},
	}
}

// Validate checks identifier and field sanity.
func (s *Session) Validate() error {
	if err := domain.ValidID(domain.PrefixSession, s.ID); err != nil {
		return err
	}
	if s.Name == "" {
		return fmt.Errorf("session: name is required")
	}
	if s.WorkspacePath == "" {
		return fmt.Errorf("session: workspace_path is required")
	}
	if s.Version < 1 {
		return fmt.Errorf("session: version must be >= 1")
	}
	if s.Kind != "" {
		if _, err := ParseKind(string(s.Kind)); err != nil {
			return err
		}
	}
	if s.Kind == KindSubagent && s.ParentSessionID == "" {
		return fmt.Errorf("session: subagent sessions require parent_session_id")
	}
	return nil
}

// Transition moves the session to to, enforcing the state machine.
func (s *Session) Transition(to Status) error {
	if !CanTransition(s.Status, to) {
		return fmt.Errorf("session: invalid transition %s -> %s", s.Status, to)
	}
	s.Status = to
	s.Version++
	s.UpdatedAt = time.Now().UTC()
	return nil
}

// Touch bumps the version without a state change (metadata updates).
func (s *Session) Touch() {
	s.Version++
	s.UpdatedAt = time.Now().UTC()
}

// Clone returns a deep copy; repositories and actors hand out copies so
// internal state is never exposed mutably.
func (s *Session) Clone() *Session {
	if s == nil {
		return nil
	}
	out := *s
	out.Config = cloneMap(s.Config)
	out.Metadata = cloneMap(s.Metadata)
	return &out
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ParseStatus converts a protocol string into a Status.
func ParseStatus(s string) (Status, error) {
	switch Status(s) {
	case Created, Active, Idle, Paused, Interrupted, Completed, Failed, Archived:
		return Status(s), nil
	}
	return "", fmt.Errorf("session: unknown status %q", s)
}

// MarshalConfig serialises the config map for storage.
func (s *Session) MarshalConfig() (string, error) {
	b, err := json.Marshal(s.Config)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// UnmarshalConfig decodes a stored config JSON document.
func UnmarshalConfig(raw string) map[string]string {
	out := map[string]string{}
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// HubCommands reads MetaHubCommands: the slash commands waiting for a
// client, oldest first.
func HubCommands(meta map[string]string) []string {
	raw := meta[MetaHubCommands]
	if raw == "" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}
