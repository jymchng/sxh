package agents

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Overview statuses (session.overview), in hub group order.
const (
	OverviewNeedsInput  = "needs_input"
	OverviewRunning     = "running"
	OverviewQueued      = "queued"
	OverviewFailed      = "failed"
	OverviewInterrupted = "interrupted"
	OverviewIdle        = "idle"
	OverviewArchived    = "archived"
	// OverviewStopped: the latest run was stopped by the user (a
	// cancelled turn, a stopped shell job); feature overview_stopped.
	OverviewStopped = "stopped"
	// OverviewWorking: Claude Code's Working group without a turn
	// running (feature overview_working): the session's background
	// agents or teammates are at work, its last turn said it goes on (or
	// the classifier could not tell), the user interrupted it, or it
	// keeps a schedule (/loop, a pending wake-up).
	OverviewWorking = "working"
)

// InterruptedByShutdown is the error of a turn sxh-daemon interrupted
// when it stopped (not a planned restart, not a crash).
const InterruptedByShutdown = "daemon shutdown"

// RespawningText is the row text of a session whose turn waits to be
// resumed after a crash (Claude Code's roster detail `exit -1;
// respawning`; application.RespawningText).
const RespawningText = "exit -1; respawning"

// StartingText is the activity of a background session that has not
// reported anything yet (Claude Code's job detail before its first
// state, 2.1.358: `"detail": "starting…"` in the job's state.json).
const StartingText = "starting…"

// JobFacts is a session's job state (Claude Code's state.json: state,
// tempo, needs, detail, output.result), decided when its latest turn
// ended (application.JobStateSource; feature overview_working).
type JobFacts struct {
	State  string `json:"state"`
	Tempo  string `json:"tempo"`
	Needs  string `json:"needs,omitempty"`
	Detail string `json:"detail,omitempty"`
	Result string `json:"result,omitempty"`
}

// Shell job states (OverviewEntry.Shell.State).
const (
	ShellRunning = "running"
	ShellDone    = "done"
	ShellFailed  = "failed"
	ShellStopped = "stopped"
)

// ShellFacts is a session's latest user shell command ("!",
// session.shell): Claude Code's shell job of the agents view.
type ShellFacts struct {
	ShellID  string `json:"shell_id"`
	Command  string `json:"command"`
	State    string `json:"state"`
	ExitCode int    `json:"exit_code"`
	// Signal is set when a signal ended the command ("SIGKILL").
	Signal string `json:"signal,omitempty"`
	// LastLine is the last non-empty output line so far.
	LastLine  string    `json:"last_line,omitempty"`
	StartedAt time.Time `json:"started_at"`
	// OutputAt is when the command last wrote output (zero: none yet).
	OutputAt time.Time `json:"output_at,omitzero"`
	EndedAt  time.Time `json:"ended_at,omitzero"`
	// Waiting: the running command wrote an unfinished line (no newline
	// after it) and nothing for ShellWaitAfter: it looks like a prompt
	// (`read -p`). Claude Code's agents view calls such a job blocked
	// and lists it under Needs input; the session's status is
	// needs_input (feature overview_shell_waiting).
	Waiting bool `json:"waiting,omitempty"`
}

// ShellWaitAfter is how long a running command is quiet at an unfinished
// line before it counts as waiting for input (Claude Code samples a job
// every 2 s).
const ShellWaitAfter = 2 * time.Second

// Activity is the row text of a shell job, in Claude Code's words: the
// last output line while it runs and once done ("(no output)" without
// one), "exit 3 — <last line>" or "SIGKILL (137)" for a failure,
// "stopped" for a stopped job.
func (s *ShellFacts) Activity() string {
	switch s.State {
	case ShellRunning:
		return s.LastLine
	case ShellStopped:
		return "stopped"
	case ShellFailed:
		head := fmt.Sprintf("exit %d", s.ExitCode)
		if s.Signal != "" {
			return fmt.Sprintf("%s (%d)", s.Signal, s.ExitCode)
		}
		if s.LastLine != "" {
			return head + " — " + s.LastLine
		}
		return head
	}
	if s.LastLine == "" {
		return "(no output)"
	}
	return s.LastLine
}

// Facts is what the daemon knows about one session, gathered by the
// application from durable state (sessions, turns, approvals, messages,
// usage events) plus the live activity tap. BuildOverview and
// BuildNodes derive the protocol shapes from it.
type Facts struct {
	SessionID string
	Name      string
	// NameSource is the session's metadata name_source: "user" once a
	// name was set by session.update (a rename), else "".
	NameSource      string
	WorkspacePath   string
	Kind            string
	ParentSessionID string
	ParentTurnID    string
	ParentCallID    string
	SessionStatus   string // ACTIVE, IDLE, ARCHIVED, ...
	CreatedAt       time.Time
	UpdatedAt       time.Time

	// Latest non-queued turn ("" when none).
	TurnID     string
	TurnStatus string
	TurnError  string
	// TurnErrorCode and TurnRetryable classify a FAILED latest turn.
	TurnErrorCode string
	TurnRetryable bool
	// ActiveTurn: the session's current turn occupies its execution slot.
	ActiveTurn bool

	PendingApprovals    int
	ApprovalTool        string // tool of the oldest pending approval
	PendingInteractions int
	QueuedTurns         int
	QueuedMessages      int
	Usage               *Usage // nil when no usage was recorded
	LastEventAt         time.Time
	LiveActivity        string // from live progress events ("" when none)
	// Summary is a running background child's progress label (Claude
	// Code's agent summary; "" when none).
	Summary         string
	AttachedClients int // distinct clients attached now

	// Subagent run data (kind=subagent only).
	Description  string
	SubagentType string
	Background   bool
	Model        string
	RunStatus    string // running|completed|... ("" when no run row)
	RunEndedAt   *time.Time
	// Foreground: a client brought this background child to the
	// foreground (agent.foreground).
	Foreground bool
	// ApprovalSince is when the oldest pending approval was requested.
	ApprovalSince *time.Time
	// Waiting is set while a child's turn has ended but its run stays
	// open on background work it started (AGENT-11).
	Waiting *Waiting
	// StalledSince is set while the running turn has made no progress
	// for the stall threshold: the time of its last progress (HUB-03).
	StalledSince *time.Time
	// Result is the final assistant text of the latest turn, on one
	// line, when that turn completed ("" otherwise).
	Result string
	// Shell is the session's latest user shell command when it is the
	// session's latest run (started after the latest turn); nil otherwise.
	Shell *ShellFacts
	// HubHolder: the session only holds an agent hub (session metadata
	// hub_holder): hubs do not list it.
	HubHolder bool
	// ShellJob: the session was created for one shell job (session
	// metadata shell_job).
	ShellJob bool
	// StartError: `sxh --bg` refused the session's command line before
	// it started (session metadata start_error, owner decision OWN-050)
	// and the session has run nothing since; StartPrompt is the prompt
	// it was given. The status is failed and the activity the detail.
	StartError, StartPrompt string
	// Cleared: a /clear replaced the session (metadata cleared_to) and
	// it ran nothing since; hubs do not list it. ClearedFrom: the
	// session is the one a /clear started (metadata cleared_from).
	Cleared     bool
	ClearedFrom string
	// Removed: the user removed the session from an agents view while
	// attached to it (metadata hub_removed_at) and it ran nothing since;
	// hubs do not list it.
	Removed bool
	// Intent is the session's first prompt on one line ("" before it):
	// Claude Code's job intent, which labels an unnamed row.
	Intent string
	// Prompt is the prompt of the running turn on one line: the
	// activity of a turn that has reported none yet, as Claude Code's
	// row reads the prompt until the first tool call.
	Prompt string
	// Starting: a background session in its first turn, which has said
	// and done nothing yet: the row reads StartingText, not the prompt.
	Starting bool
	// BackgroundJob: the session was started as a background job
	// (`sxh --bg`, a task of an agents view).
	BackgroundJob bool
	// Job is the job state of a session whose latest turn ended (nil: the
	// overview's own rules decide).
	Job *JobFacts
	// Busy counts the session's running background agents and its
	// teammates in a turn: Claude Code's busy worker (Working, spinner).
	Busy int
	// BackgroundShells counts its running background shells and
	// monitors: Claude Code's worker status "shell" (the glyph spins).
	BackgroundShells int
	// Loop: the session keeps a live schedule or was started by /loop
	// (Claude Code's session_cron in flight): a finished turn stays
	// under Working.
	Loop bool
	// Needs is what the oldest pending permission prompt or question
	// needs, in Claude Code's words (`approve Bash: ls`).
	Needs string
	// PendingCommand is the oldest slash command replied to the session
	// from an agents view that no client has run yet ("" when none).
	PendingCommand string
	// Stopped: the user stopped the session from an agents view while
	// its latest turn was its last run (turn.cancel {stop: true}).
	Stopped bool
	// Respawning: the session's turn, lost in a crash of sxh-daemon,
	// waits to be resumed (daemon.workers.respawnDelay): Claude Code's
	// worker that exited unexpectedly, `exit -1; respawning` under
	// Working until its daemon respawns it.
	Respawning bool
}

// Waiting is the background work a child waits on after its turn ended:
// running shells (managed processes it started) and running background
// subagents of its own.
type Waiting struct {
	Shells int `json:"shells"`
	// Monitors counts the monitors among Shells (Claude Code names them
	// apart: `waiting on 1 shell, 1 monitor`).
	Monitors int `json:"monitors,omitempty"`
	Agents   int `json:"agents"`
	// Descriptions are the shells' descriptions (names) when given.
	Descriptions []string  `json:"descriptions,omitempty"`
	Since        time.Time `json:"since"`
}

// OverviewEntry is one row of session.overview.
type OverviewEntry struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	// NameSource is "user" when the name was set by a rename
	// (session.update), "auto" when the daemon generated it (feature
	// session_auto_name), absent for the name given at creation (feature
	// session_name_source).
	NameSource string `json:"name_source,omitempty"`
	// Intent is the session's first prompt on one line (feature
	// overview_intent): the label of a row without a real name.
	Intent          string `json:"intent,omitempty"`
	WorkspacePath   string `json:"workspace_path"`
	Kind            string `json:"kind"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	RootSessionID   string `json:"root_session_id"`
	Depth           int    `json:"depth"`
	SessionStatus   string `json:"session_status"`
	// Status is the hub status (OverviewNeedsInput, ...).
	Status     string `json:"status"`
	TurnID     string `json:"turn_id,omitempty"`
	TurnStatus string `json:"turn_status,omitempty"`
	Activity   string `json:"activity,omitempty"`
	// Summary is a running background subagent's progress label (Claude
	// Code's agent summary, feature agent_progress_summary): rows show it
	// in place of the description.
	Summary string `json:"summary,omitempty"`
	// Error, ErrorCode and Retryable describe the failure of a session
	// whose status is failed (HUB-07); ErrorCode is empty for a turn
	// that failed before codes were recorded.
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
	// Stalled is true while a running turn has made no progress for
	// agents.stall_after_seconds; StalledSince is its last progress.
	Stalled             bool       `json:"stalled,omitempty"`
	StalledSince        *time.Time `json:"stalled_since,omitempty"`
	PendingApprovals    int        `json:"pending_approvals"`
	PendingInteractions int        `json:"pending_interactions"`
	// PendingCommand is the oldest slash command replied to the session
	// from an agents view and not run yet (feature hub_commands).
	PendingCommand    string    `json:"pending_command,omitempty"`
	NeedsInput        bool      `json:"needs_input"`
	QueuedTurns       int       `json:"queued_turns"`
	QueuedMessages    int       `json:"queued_messages"`
	Children          int       `json:"children"`
	ChildrenRunning   int       `json:"children_running"`
	ChildrenNeedInput int       `json:"children_needing_input"`
	AttachedClients   int       `json:"attached_clients"`
	Description       string    `json:"description,omitempty"`
	SubagentType      string    `json:"subagent_type,omitempty"`
	Usage             *Usage    `json:"usage,omitempty"`
	SubtreeUsage      *Usage    `json:"subtree_usage,omitempty"`
	LastActivityAt    time.Time `json:"last_activity_at"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
	// Shell is the session's latest user shell command when that is its
	// latest run (feature overview_shell): status and activity follow it.
	Shell *ShellFacts `json:"shell,omitempty"`
	// HubHolder marks a session that only holds an agent hub (session
	// metadata hub_holder "1", feature hub_holder): hubs do not list it.
	HubHolder bool `json:"hub_holder,omitempty"`
	// ShellJob marks a session created for one shell job (session.shell
	// {async, job}, feature shell_terminal): its row opens the job's
	// output, and a reply is the job's input.
	ShellJob bool `json:"shell_job,omitempty"`
	// BackgroundJob marks a session started as a background job: by
	// `sxh --bg` or as a task of an agents view (feature
	// overview_background_job). A hub tells by it a job that waits for
	// its first prompt from a session of a terminal nothing was typed
	// in, which it does not list (Claude Code lists jobs only).
	BackgroundJob bool `json:"background_job,omitempty"`
	// Cleared marks a session a /clear replaced that ran nothing since
	// (feature overview_cleared): hubs do not list it, as Claude Code's
	// /clear keeps one row. ClearedFrom, on the session the /clear
	// started, names the old one.
	Cleared     bool   `json:"cleared,omitempty"`
	ClearedFrom string `json:"cleared_from,omitempty"`
	// Removed marks a session the user removed from an agents view while
	// attached to it, that ran nothing since (feature overview_removed):
	// hubs do not list it; it stays resumable.
	Removed bool `json:"removed,omitempty"`
	// StartError is the detail of a background session that failed
	// before it started (`exit 1 before init — error: unknown option
	// '--hard-fail'`; feature session_start_error); StartPrompt the
	// prompt it was given, which a resume from an agents view runs.
	StartError  string `json:"start_error,omitempty"`
	StartPrompt string `json:"start_prompt,omitempty"`
	// Job is the session's job state once its latest turn ended (feature
	// overview_working): what the status and the activity follow.
	Job *JobFacts `json:"job_state,omitempty"`
	// Busy: background agents or teammates of the session are at work
	// (Claude Code's busy worker: Working, the spinner).
	Busy bool `json:"busy,omitempty"`
	// BackgroundShells counts the session's running background shells
	// and monitors (Claude Code's worker status "shell": the row's glyph
	// spins whatever its group).
	BackgroundShells int `json:"background_shells,omitempty"`
}

// NeedsInput reports a pending approval or interaction.
func (f Facts) NeedsInput() bool { return f.PendingApprovals+f.PendingInteractions > 0 }

// OverviewStatus derives the hub status of a session, as Claude Code
// 2.1.351's agents view groups a background session (bundle 2.1.337 qs:
// a busy worker is Working, a waiting one Needs input, then the job
// state its classifier wrote; probes 2026-12-18,
// docs/cc-parity/captures/cc-2.1.351/hubstate).
func (f Facts) OverviewStatus() string {
	switch {
	case f.SessionStatus == "ARCHIVED":
		return OverviewArchived
	case f.NeedsInput():
		return OverviewNeedsInput
	case f.ActiveTurn && f.Respawning:
		return OverviewWorking
	case f.ActiveTurn:
		return OverviewRunning
	case f.QueuedTurns > 0:
		return OverviewQueued
	case f.PendingCommand != "":
		// A command typed as a reply waits for a client to run it, as
		// Claude Code's session waits with the command's panel open.
		return OverviewNeedsInput
	case f.StartError != "":
		return OverviewFailed
	case f.Shell != nil:
		switch f.Shell.State {
		case ShellRunning:
			if f.Shell.Waiting {
				return OverviewNeedsInput
			}
			return OverviewRunning
		case ShellFailed:
			return OverviewFailed
		case ShellStopped:
			return OverviewStopped
		}
		return OverviewIdle
	case f.TurnStatus == "INTERRUPTED" && f.TurnError == InterruptedByShutdown:
		// sxh-daemon stopped (not a planned restart) while the turn ran:
		// Claude Code's `claude daemon stop` ends its background
		// sessions, which read `stopped` (probe 2026-12-18).
		return OverviewStopped
	case f.TurnStatus == "INTERRUPTED" || f.SessionStatus == "INTERRUPTED":
		// sxh-daemon lost the turn and did not resume it (a crash loop,
		// a turn of another kind): Claude Code's crashed worker, under
		// Completed in red with its detail.
		return OverviewFailed
	case f.Busy > 0:
		// Background agents or teammates at work: Claude Code's busy
		// worker, whatever the last turn concluded.
		return OverviewWorking
	case f.Stopped:
		// The user stopped it from an agents view (turn.cancel {stop}).
		return OverviewStopped
	case f.Job != nil:
		return f.Job.status(f.Loop)
	case f.Loop && f.TurnStatus == "COMPLETED":
		// A finished turn of a session that keeps a schedule (Claude
		// Code's wLe): it works on.
		return OverviewWorking
	case f.TurnStatus == "FAILED":
		return OverviewFailed
	case f.TurnStatus == "CANCELLED":
		return OverviewStopped
	}
	return OverviewIdle
}

// status is Claude Code's group of a job state (qs): failed and stopped
// are Completed, done too unless the session keeps a schedule (then it
// works on), blocked with something to ask needs input, and anything
// else is still at work.
func (j *JobFacts) status(loop bool) string {
	switch j.State {
	case "failed":
		return OverviewFailed
	case "stopped":
		return OverviewStopped
	case "done":
		if loop {
			return OverviewWorking
		}
		return OverviewIdle
	}
	if j.Tempo == "blocked" {
		return OverviewNeedsInput
	}
	return OverviewWorking
}

// AgentStatus derives the agent status of a tree node: running while a
// turn is active or queued, else the outcome of the latest turn.
func (f Facts) AgentStatus() string {
	if f.ActiveTurn || f.QueuedTurns > 0 || f.RunStatus == StatusRunning {
		return StatusRunning
	}
	switch f.TurnStatus {
	case "COMPLETED":
		return StatusCompleted
	case "FAILED":
		return StatusFailed
	case "CANCELLED":
		return StatusCancelled
	case "INTERRUPTED":
		return StatusInterrupted
	}
	return StatusIdle
}

// Activity is the short activity text of a session ("" when idle): the
// text of Claude Code's agents-view row.
func (f Facts) Activity() string {
	if f.PendingCommand != "" && !f.NeedsInput() && f.SessionStatus != "ARCHIVED" && (f.QueuedTurns == 0 || f.ActiveTurn) {
		// The row reads the command, while the turn before it runs
		// (Claude Code's row reads `/effort` then too) and after.
		return f.PendingCommand
	}
	if w := f.Waiting; w != nil && !f.ActiveTurn && f.QueuedTurns == 0 {
		return w.Text()
	}
	if f.Shell != nil && !f.NeedsInput() && !f.ActiveTurn && f.QueuedTurns == 0 && f.SessionStatus != "ARCHIVED" {
		return f.Shell.Activity()
	}
	status := f.OverviewStatus()
	if f.ActiveTurn && f.Respawning && !f.NeedsInput() {
		return RespawningText
	}
	if j := f.Job; j != nil && !f.NeedsInput() && !f.ActiveTurn && f.QueuedTurns == 0 &&
		status != OverviewInterrupted && !f.Stopped && f.TurnStatus != "INTERRUPTED" {
		// Claude Code's row: a finished job reads its result (else its
		// detail), a blocked one what it needs, any other its detail.
		switch {
		case j.State == "done" && j.Result != "":
			return j.Result
		case j.Tempo == "blocked" && j.Needs != "":
			return j.Needs
		case j.Detail != "":
			return j.Detail
		case j.State == "done":
			return f.Result
		}
	}
	switch status {
	case OverviewNeedsInput:
		if f.Needs != "" {
			return f.Needs
		}
		if f.PendingApprovals > 0 {
			if f.ApprovalTool != "" {
				return "approve " + f.ApprovalTool
			}
			return "waiting for approval"
		}
		return "answer question"
	case OverviewRunning:
		if f.LiveActivity != "" {
			return f.LiveActivity
		}
		if f.Starting {
			return StartingText
		}
		if f.Prompt != "" {
			// Claude Code's agents view: a turn reads its prompt until
			// it reports an activity (feature overview_intent).
			return f.Prompt
		}
		return "running"
	case OverviewQueued:
		if f.Prompt != "" {
			return f.Prompt
		}
		return "queued"
	case OverviewFailed:
		if f.StartError != "" {
			// Claude Code's agents view: the job's detail as it is.
			return f.StartError
		}
		if f.TurnStatus == "INTERRUPTED" && f.TurnError != "" {
			// A turn sxh-daemon lost and did not resume: the crashed
			// worker's detail as it is.
			return firstLine(f.TurnError)
		}
		msg := f.TurnError
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		if len(msg) > 120 {
			msg = msg[:120] + "…"
		}
		if msg == "" {
			return "failed"
		}
		return "failed: " + msg
	case OverviewInterrupted:
		return "interrupted"
	case OverviewStopped:
		// Claude Code's agents view: a stopped session reads `stopped`.
		return "stopped"
	case OverviewIdle, OverviewWorking:
		// A finished session reads its result (Claude Code's agents
		// view: the last assistant message); feature overview_result.
		return f.Result
	}
	return ""
}

// lastActivity is the newest of the session's last event and update.
func (f Facts) lastActivity() time.Time {
	if f.LastEventAt.After(f.UpdatedAt) {
		return f.LastEventAt
	}
	return f.UpdatedAt
}

// BuildOverview derives the overview entries. Lineage (root, depth,
// descendant counts, subtree usage) is computed over the given facts
// through subagent links only; parents missing from facts (filtered out)
// end the lineage walk. The
// result is ordered by last activity, newest first.
func BuildOverview(facts []Facts) []OverviewEntry {
	byID := make(map[string]*Facts, len(facts))
	kids := map[string][]string{}
	for i := range facts {
		f := &facts[i]
		byID[f.SessionID] = f
	}
	// Only subagent links form a tree: a fork records its origin as
	// parent but is an independent session.
	parentOf := func(f *Facts) string {
		if f.Kind != "subagent" || byID[f.ParentSessionID] == nil {
			return ""
		}
		return f.ParentSessionID
	}
	for i := range facts {
		f := &facts[i]
		if p := parentOf(f); p != "" {
			kids[p] = append(kids[p], f.SessionID)
		}
	}
	type agg struct {
		total, running, needInput int
		usage                     *Usage
	}
	memo := map[string]agg{}
	var walk func(id string, guard map[string]bool) agg
	walk = func(id string, guard map[string]bool) agg {
		if a, ok := memo[id]; ok {
			return a
		}
		guard[id] = true
		var a agg
		if u := byID[id].Usage; u != nil {
			c := *u
			a.usage = &c
		}
		for _, k := range kids[id] {
			if guard[k] {
				continue
			}
			kf := byID[k]
			a.total++
			if kf.AgentStatus() == StatusRunning {
				a.running++
			}
			if kf.NeedsInput() {
				a.needInput++
			}
			sub := walk(k, guard)
			a.total += sub.total
			a.running += sub.running
			a.needInput += sub.needInput
			if sub.usage != nil {
				if a.usage == nil {
					a.usage = &Usage{}
				}
				a.usage.Add(*sub.usage)
			}
		}
		memo[id] = a
		return a
	}
	out := make([]OverviewEntry, 0, len(facts))
	for i := range facts {
		f := &facts[i]
		root, depth := f.SessionID, 0
		seen := map[string]bool{f.SessionID: true}
		for p := parentOf(f); p != "" && !seen[p]; p = parentOf(byID[p]) {
			seen[p] = true
			root = p
			depth++
		}
		a := walk(f.SessionID, map[string]bool{})
		e := OverviewEntry{
			SessionID: f.SessionID, Name: f.Name, NameSource: f.NameSource, WorkspacePath: f.WorkspacePath,
			Kind: f.Kind, ParentSessionID: f.ParentSessionID, RootSessionID: root, Depth: depth,
			SessionStatus: f.SessionStatus, Status: f.OverviewStatus(),
			TurnID: f.TurnID, TurnStatus: f.TurnStatus, Activity: f.Activity(), Summary: f.Summary,
			PendingApprovals: f.PendingApprovals, PendingInteractions: f.PendingInteractions,
			NeedsInput: f.NeedsInput(), QueuedTurns: f.QueuedTurns, QueuedMessages: f.QueuedMessages,
			Children: a.total, ChildrenRunning: a.running, ChildrenNeedInput: a.needInput,
			AttachedClients: f.AttachedClients,
			Description:     f.Description, SubagentType: f.SubagentType,
			Usage: f.Usage, SubtreeUsage: a.usage,
			LastActivityAt: f.lastActivity(), CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt,
			Shell: f.Shell, HubHolder: f.HubHolder, ShellJob: f.ShellJob, Intent: f.Intent,
			Cleared: f.Cleared, ClearedFrom: f.ClearedFrom, Removed: f.Removed,
			StartError: f.StartError, Job: f.Job, Busy: f.Busy > 0, BackgroundShells: f.BackgroundShells,
			PendingCommand: f.PendingCommand, BackgroundJob: f.BackgroundJob,
		}
		if f.StartError != "" {
			e.StartPrompt = f.StartPrompt
		}
		if a.total == 0 {
			e.SubtreeUsage = f.Usage
		}
		if f.StalledSince != nil && e.Status == OverviewRunning {
			e.Stalled, e.StalledSince = true, f.StalledSince
		}
		if e.Status == OverviewFailed || (f.TurnStatus == "FAILED" && !f.ActiveTurn && f.QueuedTurns == 0) {
			// A turn that failed at the API keeps its error, also when
			// the user can fix it (needs_input: Claude Code's `API
			// unavailable — retry`).
			e.Error, e.ErrorCode, e.Retryable = f.TurnError, f.TurnErrorCode, f.TurnRetryable
			if f.Shell != nil && f.Shell.State == ShellFailed {
				e.Error, e.ErrorCode, e.Retryable = f.Shell.Activity(), "", false
			}
			if f.StartError != "" {
				e.Error, e.ErrorCode, e.Retryable = f.StartError, "", false
			}
		}
		out = append(out, e)
	}
	// A subagent waiting on its user makes its parent's row read what
	// it needs (Claude Code 2.1.351: the parent job's needs, `approve
	// Bash: touch sub.txt`).
	at := make(map[string]int, len(out))
	for i := range out {
		at[out[i].SessionID] = i
	}
	asked := map[string]bool{}
	for i := range facts {
		f := &facts[i]
		if !f.NeedsInput() || f.Needs == "" {
			continue
		}
		seen := map[string]bool{f.SessionID: true}
		for p := parentOf(f); p != "" && !seen[p]; p = parentOf(byID[p]) {
			seen[p] = true
			pe := &out[at[p]]
			if pe.NeedsInput || asked[p] {
				break
			}
			asked[p] = true
			pe.Activity = f.Needs
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].LastActivityAt.Equal(out[j].LastActivityAt) {
			return out[i].LastActivityAt.After(out[j].LastActivityAt)
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out
}

// NodeOf converts facts into a (childless) tree node; BuildTree nests
// them.
// Text is the panel form, Claude Code's label (2.1.337 Eat; live
// 2.1.353 `waiting on 4 subagents · <description> · since 3:16 AM`):
// `waiting on 1 shell`, `waiting on 1 shell, 1 monitor, 2 subagents`
// (2.1.337 NRn). The panel
// adds the agent's description and since when (AGENT-11, AGENT-37).
func (w *Waiting) Text() string {
	var parts []string
	if sh := w.Shells - w.Monitors; sh > 0 {
		parts = append(parts, fmt.Sprintf("%d shell%s", sh, plural(sh)))
	}
	if w.Monitors > 0 {
		parts = append(parts, fmt.Sprintf("%d monitor%s", w.Monitors, plural(w.Monitors)))
	}
	if w.Agents > 0 {
		parts = append(parts, fmt.Sprintf("%d subagent%s", w.Agents, plural(w.Agents)))
	}
	if len(parts) == 0 {
		return "waiting"
	}
	return "waiting on " + strings.Join(parts, ", ")
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func NodeOf(f Facts) *Node {
	return &Node{
		Foreground: f.Foreground, Waiting: f.Waiting, ApprovalTool: f.ApprovalTool, ApprovalSince: f.ApprovalSince, EndedAt: f.RunEndedAt,
		SessionID: f.SessionID, Name: f.Name, Kind: f.Kind,
		ParentSessionID: f.ParentSessionID, ParentTurnID: f.ParentTurnID, ParentCallID: f.ParentCallID,
		SessionStatus: f.SessionStatus, Status: f.AgentStatus(), TurnStatus: f.TurnStatus,
		Description: f.Description, SubagentType: f.SubagentType, Background: f.Background,
		Model: f.Model, Activity: f.Activity(), Usage: f.Usage,
		PendingApprovals: f.PendingApprovals, PendingInteractions: f.PendingInteractions,
		QueuedMessages: f.QueuedMessages,
		CreatedAt:      f.CreatedAt, UpdatedAt: f.UpdatedAt,
	}
}

// firstLine is s up to its first newline.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
