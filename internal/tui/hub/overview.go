// Package hub is sxh's agent hub (HUB-*, design §2.4.9) and the
// conversation surfaces for subagents and background work that share its
// data: the agent panel under the footer, the footer pills, and the
// transcript rows of the task, SendMessage and notice items.
//
// The hub screen is a dialogs.Dialog with Placement Screen. Like every
// dialog it never calls the daemon: it returns intents (the *Intent
// messages below) that the app turns into RPCs, and the app feeds the
// results back with the Set* methods. Its data is session.overview (BE-E2)
// polled while visible, or session.list plus permission.list on daemons
// without the overview; there is no global event feed in the SDK yet, so
// the hub always polls and says so.
//
// Dependencies: state, dialogs (the Dialog contract), transcript and
// statusline (renderer and segment registration), keymap and the leaf
// packages. Never daemonlink.
package hub

import (
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Overview statuses (session.overview "status").
const (
	StatusNeedsInput  = "needs_input"
	StatusRunning     = "running"
	StatusQueued      = "queued"
	StatusFailed      = "failed"
	StatusInterrupted = "interrupted"
	StatusIdle        = "idle"
	StatusArchived    = "archived"
	// StatusStopped: the latest run was stopped by the user (feature
	// overview_stopped; Claude Code's `stopped`).
	StatusStopped = "stopped"
	// StatusWorking: Claude Code's Working group without a running turn
	// (feature overview_working): background agents at work, a turn that
	// said it goes on, an interrupted turn, a schedule.
	StatusWorking  = "working"
	StatusStarting = "starting" // client-side: dispatched, first poll not back yet
)

// JobState is a session's job state once its latest turn ended
// (session.overview job_state, feature overview_working): Claude Code's
// state, tempo, needs, detail and output.result.
type JobState struct {
	State  string `json:"state"`
	Tempo  string `json:"tempo"`
	Needs  string `json:"needs,omitempty"`
	Detail string `json:"detail,omitempty"`
	Result string `json:"result,omitempty"`
}

// terminalJob reports a job state after which the session does nothing
// more by itself: done, failed, stopped.
func terminalJob(state string) bool {
	return state == "done" || state == "failed" || state == "stopped"
}

// Shell job states (session.overview shell.state, feature overview_shell).
const (
	ShellRunning = "running"
	ShellDone    = "done"
	ShellFailed  = "failed"
	ShellStopped = "stopped"
)

// Shell is a session's latest user shell command when that is its latest
// run: Claude Code's `!` job of the agents view.
type Shell struct {
	ShellID   string    `json:"shell_id"`
	Command   string    `json:"command"`
	State     string    `json:"state"`
	ExitCode  int       `json:"exit_code"`
	Signal    string    `json:"signal,omitempty"`
	LastLine  string    `json:"last_line,omitempty"`
	StartedAt time.Time `json:"started_at"`
	OutputAt  time.Time `json:"output_at"`
	EndedAt   time.Time `json:"ended_at"`
	// Waiting: the running job stopped at an unfinished line (a prompt);
	// the entry's status is needs_input (feature overview_shell_waiting).
	Waiting bool `json:"waiting,omitempty"`
}

// Entry is one session.overview entry.
type Entry struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	// NameSource is "user" when a rename set the name (session.overview
	// name_source, feature session_name_source), "auto" when sxh-daemon
	// generated it (feature session_auto_name); "" for the name given
	// at creation (the prompt or the workspace and time).
	NameSource string `json:"name_source,omitempty"`
	// Intent is the session's first prompt on one line (session.overview
	// intent, feature overview_intent): Claude Code's job intent, whose
	// first three words label a row without a real name.
	Intent          string `json:"intent,omitempty"`
	WorkspacePath   string `json:"workspace_path"`
	Kind            string `json:"kind"`
	ParentSessionID string `json:"parent_session_id"`
	RootSessionID   string `json:"root_session_id"`
	Depth           int    `json:"depth"`
	SessionStatus   string `json:"session_status"`
	Status          string `json:"status"`
	TurnID          string `json:"turn_id"`
	TurnStatus      string `json:"turn_status"`
	Activity        string `json:"activity"`
	// Summary is a running background subagent's progress label
	// (feature agent_progress_summary).
	Summary              string            `json:"summary,omitempty"`
	PendingApprovals     int               `json:"pending_approvals"`
	PendingInteractions  int               `json:"pending_interactions"`
	NeedsInput           bool              `json:"needs_input"`
	QueuedTurns          int               `json:"queued_turns"`
	QueuedMessages       int               `json:"queued_messages"`
	Children             int               `json:"children"`
	ChildrenRunning      int               `json:"children_running"`
	ChildrenNeedingInput int               `json:"children_needing_input"`
	Description          string            `json:"description"`
	SubagentType         string            `json:"subagent_type"`
	Usage                *state.TokenUsage `json:"usage,omitempty"`
	SubtreeUsage         *state.TokenUsage `json:"subtree_usage,omitempty"`
	LastActivityAt       time.Time         `json:"last_activity_at"`
	CreatedAt            time.Time         `json:"created_at"`
	UpdatedAt            time.Time         `json:"updated_at"`
	ForkedFrom           string            `json:"forked_from_turn_id,omitempty"`
	Metadata             map[string]string `json:"metadata,omitempty"`
	// shellSeen is when the hub last saw the running shell job's output
	// change (set by SetOverview; drives the spinner).
	shellSeen time.Time

	// AttachedClients counts the clients attached to the session now
	// (the ` ● n` badge, HUB-05).
	AttachedClients int `json:"attached_clients,omitempty"`
	// Stalled: the daemon saw no progress of the running turn for its
	// stall threshold (session.overview stalled, HUB-03).
	Stalled bool `json:"stalled,omitempty"`
	// Shell is the session's shell job (session.overview shell).
	Shell *Shell `json:"shell,omitempty"`
	// HubHolder: the session only holds an agent hub (session.overview
	// hub_holder): the hub does not list it.
	HubHolder bool `json:"hub_holder,omitempty"`
	// ShellJob: the session was created for one shell job
	// (session.overview shell_job, feature shell_terminal): Enter opens
	// the job's output and a reply is the job's input.
	ShellJob bool `json:"shell_job,omitempty"`
	// Cleared: a /clear replaced the session and it ran nothing since
	// (session.overview cleared): the hub does not list it, as Claude
	// Code 2.1.341's /clear keeps one row. ClearedFrom: the session a
	// /clear started (it names the old one).
	Cleared     bool   `json:"cleared,omitempty"`
	ClearedFrom string `json:"cleared_from,omitempty"`
	// Removed: the user removed the session from an agents view while
	// attached to it and it ran nothing since (session.overview
	// removed): the hub does not list it unless a client is attached.
	Removed bool `json:"removed,omitempty"`
	// StartError: the background session failed before it started
	// (session.overview start_error, feature session_start_error; owner
	// decision OWN-050): the row reads the detail, and Enter resumes it
	// by running StartPrompt, as Claude Code's agents view respawns the
	// job.
	StartError  string `json:"start_error,omitempty"`
	StartPrompt string `json:"start_prompt,omitempty"`
	// PendingCommand is the first slash command kept for the session
	// until a client opens it (feature hub_commands).
	PendingCommand string `json:"pending_command,omitempty"`
	// BackgroundJob: started by `sxh --bg` or as an agents view's task
	// (feature overview_background_job).
	BackgroundJob bool `json:"background_job,omitempty"`
	// Job is the session's job state (feature overview_working).
	Job *JobState `json:"job_state,omitempty"`
	// Busy: background agents or teammates of the session are at work
	// (Claude Code's busy worker): the row spins.
	Busy bool `json:"busy,omitempty"`
	// BackgroundShells counts the session's running background shells
	// and monitors (Claude Code's worker status shell): the row spins,
	// whatever its group.
	BackgroundShells int `json:"background_shells,omitempty"`
	// working: the daemon groups as Claude Code does (Options.Working,
	// set by SetOverview).
	working bool
	// fresh marks a session that never got a prompt (set by SetOverview
	// on a daemon with overview_intent): Claude Code lists it under
	// Needs input as `send a prompt to start`.
	fresh bool
	// awaiting marks the session the hub was opened from, moved to the
	// background (Options.Moved), idle after a turn that ended well:
	// Claude Code 2.1.341 lists it under Needs input (`1 awaiting
	// input`, `✻ hi  OK.`) and its notice ends `and keep it running`,
	// where a session dispatched from the agents view goes to Completed.
	awaiting bool
	// WaitSince is when the session started waiting (needs-you age); the
	// app fills it from the oldest pending approval when known.
	WaitSince time.Time `json:"-"`
	// WaitDetail names what is waiting ("approve Bash: ls").
	WaitDetail string `json:"-"`
}

// MetaHubHolder is the session metadata key ("1") of a session created
// only to hold an agent hub (`sxh agents`): hubs do not list it.
const MetaHubHolder = "hub_holder"

// MetaHubRemovedAt is the session metadata key (session.update
// merge_metadata; the daemon stamps the time) of a session the user
// removed from an agents view while attached to it.
const MetaHubRemovedAt = "hub_removed_at"

// Title is the row title: the name, else the description, else the id.
func (e *Entry) Title() string {
	switch {
	case strings.TrimSpace(e.Name) != "":
		return e.Name
	case e.Description != "":
		return e.Description
	}
	return e.SessionID
}

// Group is a hub section (HUB-03).
type Group int

// The groups are Claude Code's agents view (2.1.336): Needs input,
// Working, Completed (owner decision 2026-12-04). The Go names keep their
// first meaning: GroupNeedsYou is Needs input, GroupRunning Working,
// GroupIdle Completed.
const (
	GroupNeedsYou Group = iota
	GroupRunning
	GroupIdle
)

func (g Group) String() string {
	switch g {
	case GroupNeedsYou:
		return "Needs input"
	case GroupRunning:
		return "Working"
	}
	return "Completed"
}

// key is the section's stored name (manual order, folded groups): the
// names from before the groups took Claude Code's words, so stored
// preferences keep working.
func (g Group) key() string {
	switch g {
	case GroupNeedsYou:
		return "needs-you"
	case GroupRunning:
		return "running"
	}
	return "idle"
}

// groupOf derives a row's group from the overview status (HUB-03), as
// Claude Code 2.1.351 does (bundle 2.1.337 `qs`; probes 2026-12-18): a
// session that asks something, waits for a decision or whose last turn
// ended on a question or an error the user can fix needs input; a
// running, queued or starting one works, and so does one whose
// background agents are at work, whose last turn said it goes on or was
// interrupted, or that keeps a schedule (status working); every other
// one, failed and stopped included, is completed (Claude Code lists a
// failed session under Completed in red). A stalled turn stays under
// Working: Claude Code has no such signal, its turn ends with an API
// error once the stream times out.
func groupOf(e *Entry) Group {
	switch {
	case e.NeedsInput || e.Status == StatusNeedsInput || e.ChildrenNeedingInput > 0 || e.fresh || e.awaiting:
		return GroupNeedsYou
	case e.Status == StatusRunning || e.Status == StatusQueued || e.Status == StatusStarting || e.Status == StatusWorking:
		return GroupRunning
	}
	return GroupIdle
}

// turnRuns reports a row under Working whose turn runs (or is about
// to): a reply steers it. A session at work without a turn (status
// working) takes a reply as a new turn.
func turnRuns(e *Entry) bool { return e.Status != StatusWorking }

// named reports a row with a real name: the user's (a rename) or a
// generated one. The name given at creation is a placeholder.
func named(e *Entry) bool {
	return strings.TrimSpace(e.Name) != "" && (e.NameSource == "user" || e.NameSource == "auto")
}

// neverPrompted reports a session nothing ever ran in: no turn, no shell
// command, nothing queued, no prompt.
func neverPrompted(e *Entry) bool {
	return e.Kind != "subagent" && e.Kind != "fork" && e.ForkedFrom == "" && e.TurnID == "" && e.Shell == nil &&
		e.QueuedTurns == 0 && e.Intent == "" && e.Status == StatusIdle
}

// unlisted reports a session the view does not list: one of a terminal
// that nothing was ever typed in. Claude Code 2.1.358's view lists jobs,
// and a session left without a prompt is none (live, OWN-129: `claude`
// started and left, then `claude agents`: no row; sxh listed `new
// session  send a prompt to start` under Needs input for each).
//
// Only where nothing is lost by it. The row stays for a session a
// client is attached to (the one this view was opened from too), one
// the person named, one with a draft kept by this client, with a
// message or command waiting, with a child, for a background job that
// waits for its first prompt (`sxh --bg` without one: Claude Code lists
// it so), for the session that follows a /clear, and whenever the
// daemon does not tell jobs from terminal sessions. The session itself
// is not touched: `sxh --resume` still finds it.
func (h *Hub) unlisted(e *Entry) bool {
	if !h.o.BackgroundJobs || !e.fresh || e.BackgroundJob || e.AttachedClients > 0 || h.mine(e.SessionID) {
		return false
	}
	if e.NameSource == "user" || (!h.o.NameSource && strings.TrimSpace(e.Name) != "") {
		return false
	}
	if e.QueuedMessages > 0 || e.PendingCommand != "" || e.Children > 0 || e.ClearedFrom != "" || e.StartError != "" ||
		e.PendingApprovals > 0 || e.PendingInteractions > 0 {
		return false
	}
	return h.o.HasDraft == nil || !h.o.HasDraft(e.SessionID)
}

// intentOf is the text a row is labelled after, Claude Code's job
// intent: the first prompt, or the command of a shell job.
func intentOf(e *Entry) string {
	if e.Intent != "" {
		return e.Intent
	}
	if e.Shell != nil {
		return e.Shell.Command
	}
	return ""
}

// labelMax is the width of a label made from an intent (Claude Code: 25).
const labelMax = 25

// intentLabel is Claude Code's label of an unnamed job (agents view
// 2.1.337, bundle `tn`): the first three words of its intent, with … when
// there are more, cut to labelMax columns (the last one …). "" for an
// intent without words.
func intentLabel(intent string) string {
	words := strings.Fields(term.Sanitize(intent, term.Inline))
	if len(words) == 0 {
		return ""
	}
	label := strings.Join(words, " ")
	if len(words) > 3 {
		label = strings.Join(words[:3], " ") + "…"
	}
	if term.Width(label) <= labelMax {
		return label
	}
	return term.Truncate(label, labelMax)
}

// shellRunning reports a row whose shell job runs.
func shellRunning(e *Entry) bool { return e.Shell != nil && e.Shell.State == ShellRunning }

// stopped reports a row whose latest run the user stopped: the daemon
// says so (status stopped), or, on a daemon without that status, the
// latest turn of an idle session was cancelled. A daemon with
// overview_working tells a stop (Ctrl+X) from an interrupt (Esc, which
// leaves the session as it was).
func stopped(e *Entry) bool {
	if e.Status == StatusStopped {
		return true
	}
	return !e.working && e.Status == StatusIdle && strings.EqualFold(e.TurnStatus, "CANCELLED") && e.Shell == nil
}

// reasonChip is the `Needs input` chip (HUB-03): approval ×N, question,
// failed, interrupted.
func reasonChip(e *Entry) string {
	switch {
	case e.PendingApprovals > 0:
		return "approval ×" + itoa(e.PendingApprovals)
	case e.PendingInteractions > 0:
		return "question"
	case e.ChildrenNeedingInput > 0:
		return "approval ×" + itoa(e.ChildrenNeedingInput) + " from a subagent"
	case e.Status == StatusFailed:
		return "failed"
	case e.Status == StatusInterrupted:
		return "interrupted"
	}
	return ""
}

// sortGroup orders rows inside a group with a key that does not change
// while the user looks (HUB-03): oldest wait first, creation time,
// newest failure, last activity.
func sortGroup(g Group, rows []*Entry) {
	sort.SliceStable(rows, func(i, j int) bool { return rowLess(g, rows[i], rows[j]) })
}

// rowLess is sortGroup's order.
func rowLess(g Group, a, b *Entry) bool {
	switch g {
	case GroupNeedsYou:
		wa, wb := waitStart(a), waitStart(b)
		if !wa.Equal(wb) {
			return wa.Before(wb)
		}
	case GroupRunning:
		// Claude Code 2.1.358 (live): the row updated last stands first.
		// A new session, a prompt sent to one, a tool call in its turn
		// and the turn's end each put it on top (its job file's
		// `updatedAt`). sxh listed by creation time, oldest first.
		la, lb := lastActive(a), lastActive(b)
		if !la.Equal(lb) {
			return la.After(lb)
		}
	default:
		la, lb := lastActive(a), lastActive(b)
		if !la.Equal(lb) {
			return la.After(lb)
		}
	}
	return a.SessionID < b.SessionID
}

func waitStart(e *Entry) time.Time {
	if !e.WaitSince.IsZero() {
		return e.WaitSince
	}
	return lastActive(e)
}

func lastActive(e *Entry) time.Time {
	if !e.LastActivityAt.IsZero() {
		return e.LastActivityAt
	}
	if !e.UpdatedAt.IsZero() {
		return e.UpdatedAt
	}
	return e.CreatedAt
}

// FromSessions builds coarse entries from session.list (daemons without
// session.overview): running when a turn is current, idle otherwise; the
// pending approvals of permission.list mark needs-you rows.
func FromSessions(list []state.SessionInfo, pending []state.Approval) []Entry {
	waiting := map[string][]state.Approval{}
	for _, a := range pending {
		if a.State == "" || a.State == state.ApprovalPending {
			waiting[a.SessionID] = append(waiting[a.SessionID], a)
		}
	}
	var out []Entry
	for _, s := range list {
		if strings.EqualFold(s.Status, "ARCHIVED") || s.Metadata[MetaHubHolder] != "" {
			continue
		}
		e := Entry{SessionID: s.ID, Name: s.Name, NameSource: s.Metadata["name_source"], WorkspacePath: s.WorkspacePath, SessionStatus: s.Status,
			Status: StatusIdle, TurnID: s.CurrentTurnID, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt, LastActivityAt: s.UpdatedAt}
		if s.CurrentTurnID != "" {
			e.Status, e.Activity = StatusRunning, "running"
		}
		if strings.EqualFold(s.Status, "FAILED") {
			e.Status = StatusFailed
		}
		if ws := waiting[s.ID]; len(ws) > 0 {
			e.Status, e.NeedsInput, e.PendingApprovals = StatusNeedsInput, true, len(ws)
			sort.Slice(ws, func(i, j int) bool { return ws[i].CreatedAt.Before(ws[j].CreatedAt) })
			e.WaitSince = ws[0].CreatedAt
			e.Activity = "waiting for approval: " + ws[0].Tool
		}
		out = append(out, e)
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
