package hub

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the hub's dialog id.
const ID = "hub"

// PollEvery is the hub refresh cadence while it is visible (HUB-17).
const PollEvery = 2 * time.Second

// Spinner step of animating hub rows (HUB-15: 120 ms as Claude Code's
// agents view, one shared phase).
const spinStep = 120 * time.Millisecond

// freshFor is how long after its last activity a running row animates.
// Claude Code 2.1.358 (live): the glyph of a session whose request the
// model does not answer keeps turning, and was steady once its job had
// not been updated for five minutes (turning at 4 min 36 s, steady at
// 5 min 17 s). sxh stopped it after 5 s.
const freshFor = 5 * time.Minute

// shellFreshFor is how long a running shell job's row animates after the
// hub saw its output change: one poll period (PollEvery) and a margin, so
// a job that prints in every period never stops spinning.
const shellFreshFor = PollEvery + 800*time.Millisecond

// maxAnimating bounds the rows that spin at once (HUB-15).
const maxAnimating = 12

// Hub keymap context and actions (HUB-11). Printable keys (space, x) act
// only while the dispatch input is empty; otherwise they are text.
const (
	Context keymap.Context = "agentsHub"

	ActUp      keymap.Action = "hub:up"
	ActDown    keymap.Action = "hub:down"
	ActTop     keymap.Action = "hub:top"
	ActBottom  keymap.Action = "hub:bottom"
	ActGroupUp keymap.Action = "hub:groupPrev"
	ActGroupDn keymap.Action = "hub:groupNext"
	ActOpen    keymap.Action = "hub:open"
	ActAttach  keymap.Action = "hub:attach"
	ActPeek    keymap.Action = "hub:peek"
	ActStop    keymap.Action = "hub:stop"
	// ActTerminate stops a session for good after a confirmation (HUB-12).
	ActTerminate keymap.Action = "hub:terminate"
	ActFork      keymap.Action = "hub:fork"
	ActRefresh   keymap.Action = "hub:refresh"
	ActDispOpen  keymap.Action = "hub:dispatchOpen"
	ActBack      keymap.Action = "hub:back"
	ActOpenNth   keymap.Action = "hub:openNth"
	ActQuit      keymap.Action = "hub:quit"
	ActHelp      keymap.Action = "hub:help"
	ActSessions  keymap.Action = "hub:sessions"
	ActApprove   keymap.Action = "hub:approvals"
	ActChildren  keymap.Action = "hub:children"
	ActPin       keymap.Action = "hub:pin"
	ActRename    keymap.Action = "hub:rename"
	ActMoveUp    keymap.Action = "hub:moveUp"
	ActMoveDown  keymap.Action = "hub:moveDown"
	ActGroupBy   keymap.Action = "hub:groupMode"
	ActFind      keymap.Action = "hub:find"
)

// hubBindings are the hub's default keys, in help order (HUB-11).
var hubBindings = []struct {
	a    keymap.Action
	desc string
	keys []string
}{
	{ActUp, "Select the previous row", []string{"up"}},
	{ActDown, "Select the next row", []string{"down"}},
	{ActTop, "Select the first row", []string{"home", "pgup"}},
	{ActBottom, "Select the last row", []string{"end", "pgdown"}},
	{ActGroupUp, "Jump to the previous group", []string{"alt+up", "ctrl+up"}},
	{ActGroupDn, "Jump to the next group", []string{"alt+down", "ctrl+down"}},
	{ActOpen, "Attach to the session, collapse a group, or dispatch the typed task", []string{"enter"}},
	{ActAttach, "Attach to the selected session", []string{"right"}},
	{ActOpenNth, "Attach to the n-th visible session", []string{"alt+1", "alt+2", "alt+3", "alt+4", "alt+5", "alt+6", "alt+7", "alt+8", "alt+9"}},
	{ActPeek, "Peek at the selected session", []string{"space"}},
	{ActChildren, "Show or hide the session's subagents", []string{"tab"}},
	{ActStop, "Stop the session; again within 2 s deletes it (on a group header: every session in it)", []string{"ctrl+x", "alt+x"}},
	{ActTerminate, "Terminate the session for good (turns, subagents, processes), after a confirmation", []string{"alt+shift+x"}},
	{ActFork, "Fork the selected session", []string{"alt+f"}},
	{ActPin, "Pin the session to the top, or unpin it", []string{"ctrl+t", "alt+p"}},
	{ActRename, "Rename the session in place", []string{"ctrl+r", "alt+r"}},
	{ActMoveUp, "Move the session up in its group", []string{"shift+up"}},
	{ActMoveDown, "Move the session down in its group", []string{"shift+down"}},
	{ActGroupBy, "Switch views: group by state or by workspace", []string{"ctrl+s", "alt+g"}},
	{ActFind, "Filter the list (state: name: ws: agent: tag:)", []string{"ctrl+f"}},
	{ActSessions, "Open the sessions browser (also /resume)", nil},
	{ActApprove, "Show pending approvals and questions", []string{"alt+a"}},
	{ActRefresh, "Refresh the list now", []string{"ctrl+l", "alt+l"}},
	{ActDispOpen, "Dispatch the typed task and attach", []string{"ctrl+enter"}},
	{ActHelp, "Show the shortcuts (?) or every hub key (f1)", []string{"?", "f1"}},
	{ActBack, "Close the peek, clear the input, or leave the hub", []string{"esc"}},
	{ActQuit, "Quit sxh (sessions keep running in sxh-daemon)", []string{"ctrl+q"}},
}

func init() {
	keymap.RegisterContext(Context, keymap.Global)
	for _, b := range hubBindings {
		keymap.RegisterAction(keymap.ActionInfo{Name: b.a, Description: b.desc})
		for _, k := range b.keys {
			keymap.RegisterBinding(keymap.Binding{Context: Context, Keys: k, Action: b.a})
		}
	}
}

// ---- intents (handled by the app) ----

type (
	// RefreshIntent asks for a new overview now.
	RefreshIntent struct{}
	// AttachIntent opens a session in the conversation view.
	AttachIntent struct{ SessionID string }
	// PeekIntent loads the peek data of a session.
	PeekIntent struct{ SessionID string }
	// DispatchIntent creates a session with a first turn (HUB-10): in a
	// worktree when Worktree, configured with the hub defaults; Shell runs
	// Text as a shell job (session.shell) instead of a turn.
	DispatchIntent struct {
		Model, Effort, Mode string
		// Fast is "on" or "off" when /fast set it for new sessions
		// from this view ("" = the configured default).
		Fast      string
		Worktree  bool
		Workspace string // "" = the hub's workspace
		Shell     bool
		Text      string
		Attach    bool
		// Name is the session's title when the form gave one.
		Name string
		// Command is the skill, custom command or workflow the new
		// session runs with Args (a "/name args" task chosen from the "/"
		// menu, as Claude Code 2.1.341's agents view starts one).
		Command, Args string
		// Agent is the agent the task's leading "@name" (or
		// "@agent-name") names, one of the view's "@" menu; Text is the
		// task without it. Claude Code 2.1.358's view starts such a
		// task as `--agent name` (live, captures
		// cc-2.1.358/session-marks: job template rev, prompt "zwait
		// eight" for "@rev zwait eight").
		Agent string
	}
	// ReplyIntent sends peek reply text: Mode is "steer" (running),
	// "queue" (busy, no steering), "submit" (idle), "shell" (a `!`
	// reply: the command runs in the session, MSG-18) or "command" (a
	// slash command of the session, kept until a client opens it).
	ReplyIntent struct {
		SessionID, TurnID, Text, Mode string
		// ShellID names the running shell job a "job" reply is the input
		// of (Mode "job": the text is written to the job's terminal).
		ShellID string
	}
	// DecideIntent decides an approval from the peek (HUB-09).
	DecideIntent struct {
		SessionID, ApprovalID string
		Approve               bool
		Scope, Note           string
	}
	// StopIntent interrupts a session's active turn.
	// ShellID names the running shell job to stop instead (HUB-25).
	StopIntent struct{ SessionID, TurnID, ShellID string }
	// DeleteIntent deletes a session for good (Ctrl+X twice, as Claude
	// Code: session.archive then session.delete).
	// Worktree is the answer about the session's git worktree: "" (not
	// asked yet), WorktreeKeep, WorktreeRemove or WorktreeDiscard.
	DeleteIntent struct{ SessionID, Worktree string }
	// ArchiveIntent archives a session (/archive in the peek reply:
	// reversible, history kept).
	ArchiveIntent struct{ SessionID string }
	// TerminateIntent stops a session for good (session.terminate).
	TerminateIntent struct{ SessionID, Name string }
	// ForkIntent forks a session (HUB-20).
	ForkIntent struct{ SessionID string }
	// LeaveIntent closes the hub: back to the conversation, or quit when
	// the hub is the first screen. End names the session to delete
	// before quitting: the one the hub was opened from when it never got
	// a prompt (Claude Code ends such a session on exit).
	LeaveIntent struct {
		Quit bool
		End  string
		// Silent: no resume line on the way out (Claude Code 2.1.341
		// prints none when sxh is left from the agents view, the
		// session it came from keeps running there).
		Silent bool
		// Removed names the session the view came from when the user
		// removed it: the way out prints how to resume it.
		Removed string
	}
	// AttachChildIntent opens a subagent session in its root's child
	// view (a Tab-expanded child row).
	AttachChildIntent struct{ RootID, ChildID string }
	// TreeIntent loads a row's subagent tree (session.tree) for Tab.
	TreeIntent struct{ SessionID string }
	// RenameIntent renames a session (session.update); Old is the name
	// it had and OldSource its name_source, put back if the update fails.
	RenameIntent struct{ SessionID, Name, Old, OldSource string }
	// DeleteManyIntent deletes every session of a group (Ctrl+X twice on
	// its header).
	DeleteManyIntent struct {
		SessionIDs []string
		Label      string
		Worktree   string // as DeleteIntent's
	}
	// SessionsIntent opens the sessions browser (TUI-4's picker).
	SessionsIntent struct{}
	// ApprovalsIntent opens the pending approvals overlay (/approvals).
	ApprovalsIntent struct{}
	// PrefsIntent asks the app to store the hub's choices.
	PrefsIntent struct{ Prefs Prefs }
)

func emit(m tea.Msg) tea.Cmd { return func() tea.Msg { return m } }

// The answers about a removed session's git worktree (SESS-16).
const (
	WorktreeKeep    = "keep"
	WorktreeRemove  = "remove"
	WorktreeDiscard = "discard" // remove with work that is on no remote
)

// Confirm asks a yes/no question on the hub's bottom line: y emits yes,
// n emits no, anything else cancels.
func (h *Hub) Confirm(text string, yes, no tea.Msg) {
	h.confirm = &confirmation{text: text, run: func() tea.Cmd { return emit(yes) }, no: func() tea.Cmd { return emit(no) }}
}

// Options configure the hub.
type Options struct {
	// Commands lists the conversation's commands for the "/" menu (nil:
	// only those the agents view runs itself); DefaultToAgents is the
	// defaultToAgentsView setting, which picks /config's hint.
	Commands        func() []MenuCommand
	DefaultToAgents bool
	Workspace       string // dispatch workspace (defaults line)
	Model           string // default model of new sessions, when known
	// ModelName is a model's name as the header shows it (Claude Code's
	// `Opus 5.5`) for a model id or alias; ok is false for an unknown
	// model (nil: every name is known and shown as typed).
	ModelName func(model string) (name string, ok bool)
	// EffortFor is the effort a new session on model starts at, "" for
	// a model that takes none (nil: Effort).
	EffortFor func(model string) string
	// Ultracode: new sessions start in ultracode.
	Ultracode bool
	// Models are the /model picker's rows; Fast is whether new sessions
	// start in fast mode ("on" or "off", "" when unknown); CanFast
	// offers /fast.
	Models        []PickModel
	Fast          string
	CanFast       bool
	Version       string
	DaemonVersion string
	CanSubmit     bool
	CanApprove    bool
	// CameFrom is the session the user left (selected and marked).
	CameFrom      string
	CameFromTitle string
	// ClearedHeld is the session a /clear replaced CameFrom with after
	// the agents view had opened in this client: until CameFrom runs
	// something, its row shows the old session's (Claude Code 2.1.341's
	// background job keeps its row across /clear; live, cc-clear-hub k3).
	ClearedHeld string
	// Holder is the session that only holds this root hub (`sxh agents`,
	// HUB-27): it is never listed, as Claude Code's agents view has no
	// session of its own.
	Holder string
	// Attached is the session this client is attached to behind the hub
	// (the one `sxh agents` opened, when there is no CameFrom): it is
	// never removed from here and does not count as another client.
	Attached string
	// Root is true when the hub is the first screen (sxh agents):
	// Esc quits instead of returning.
	Root bool
	// Live reports a global event feed; without it the hub polls and
	// says so (HUB-17).
	Live bool
	// Reduced motion: static glyphs (HUB-15).
	Motion anim.Motion
	// Prefs are the stored hub choices (pins, order, grouping, seen).
	Prefs Prefs
	// Effort and Mode are the session defaults shown on the defaults line
	// ("" when the daemon decides).
	Effort, Mode string
	// CanShell: the daemon runs user shell commands (session.shell), so "!"
	// starts a shell job.
	CanShell bool
	// CanCommand: a slash command typed as a reply is kept for the
	// session (feature hub_commands) and runs when a client opens it.
	CanCommand bool
	// CanWorktree: the daemon isolates a new session in a git worktree
	// (feature session_background, or session.create_worktree).
	CanWorktree bool
	// NameSource: the daemon tells a renamed session's name from the one
	// given at creation (Entry.NameSource, feature session_name_source).
	// Without it every name counts as the user's for Ctrl+R.
	NameSource bool
	// BackgroundJobs: the daemon marks the sessions started as
	// background jobs (Entry.BackgroundJob, feature
	// overview_background_job): a terminal's session nothing was typed
	// in is then not listed (unlisted).
	BackgroundJobs bool
	// HasDraft reports that this client keeps a draft for the session
	// (nil: none known): such a session stays listed.
	HasDraft func(sessionID string) bool
	// Intent: the daemon reports each session's first prompt
	// (Entry.Intent, feature overview_intent). Rows are then labelled as
	// Claude Code labels them: a real name, else the first three words
	// of the prompt or the command, else `current session` or `new
	// session`; a session that never got a prompt needs input.
	Intent bool
	// Terminal: the daemon serves a shell job's terminal (feature
	// shell_terminal): Enter on a job opens its output, a reply is its
	// input and an ended job refuses one.
	Terminal bool
	// Working: the daemon groups sessions as Claude Code's agents view
	// does (feature overview_working): status working, job_state, busy,
	// background_shells; a cancelled turn reads stopped only when the
	// daemon says so (Ctrl+X sends turn.cancel {stop}, Esc does not).
	Working bool
	// Moved: the hub was opened from the session this client started in
	// (not from one it opened from a hub): Claude Code's notice `Your
	// session moved to the background` shows.
	Moved bool
	// Home is the user's home directory, for the `~` form of the
	// header's folder.
	Home string
	// MovedAt is when this client first opened the view from that
	// session: Claude Code's job of a session starts when the session
	// moves to the background, and its row's age counts from then
	// (2.1.358, live: `hello  OK.  16s` beside tasks started later, and
	// `createdAt` of its job file is the time of ←).
	MovedAt time.Time
	// MovedEarlier are the other sessions this client moved to the
	// background, with the time of each move. Claude Code 2.1.358
	// (live): after another session was opened from the view and left
	// again, the first one is still listed under Needs input, its age
	// counting from its move; sxh listed it under Completed.
	MovedEarlier map[string]time.Time
	// StillRunning: the hub was opened by Ctrl+C twice in a session
	// that had moved to the background: Claude Code 2.1.358 does not
	// leave then, it shows the agents view with `session still running
	// · ctrl+x to stop · enter to return · ? for shortcuts` under the
	// session's row (live, captures cc-2.1.358/exit-running). Ctrl+C
	// twice in the view leaves, and the session keeps running.
	StillRunning bool
}

// Defaults are the hub-only settings of new sessions (HUB-10): /model,
// /effort, /mode and /isolate change them for the hub's dispatches, never
// for the session the user came from.
type Defaults struct {
	Model, Effort, Mode string
	Fast                string // "on", "off" or "" (the configured default)
	Isolate             string // "worktree" (default, as Claude Code), "shared" or "ask"
	Workspace           string // "" = the hub's workspace
	// Title names the next session (one dispatch; "" = named after its
	// task). Foreground opens every dispatched session instead of
	// leaving it in the background (SESS-04).
	Title      string
	Foreground bool
}

// PeekData is what the peek panel shows.
type PeekData struct {
	SessionID string
	Items     []state.Item     // last conversation items, oldest first
	Approvals []state.Approval // pending approvals, the session's own first
	Turn      *state.Turn      // latest turn
	Err       string
	// ChildTitles names the subagent sessions whose approvals are listed
	// (HUB-13: a child's request surfaces on its root row).
	ChildTitles map[string]string
	// Questions are the session's pending questions (AskUserQuestion).
	Questions []state.Interaction
	// Tree is the session's subagent tree (nil: not read); the peek
	// counts its children and shows up to two of them (HUB-07).
	Tree *state.TreeNode
	// FilesChanged are the files the latest turn changed (session.changes).
	FilesChanged []string
	// Queued are the session's waiting messages by sender (MSG-18), read
	// from session.messages {state: pending}; nil: not read.
	Queued []QueuedFrom
}

// QueuedFrom counts one sender's undelivered messages: `queued 2 · from
// @api-worker`.
type QueuedFrom struct {
	From string // `@<handle>`, else the sender's label
	N    int
}

// QuestionIntent answers a question from the peek (interaction.answer).
type QuestionIntent struct {
	SessionID, InteractionID string
	Answers                  map[string]any
}

// Hub is the agent hub screen.
type Hub struct {
	o       Options
	entries map[string]*Entry
	// bandNotes are the agents view's notifications (notify.go).
	bandNotes bandNoteState
	sel       string // selection key (a session id, a header or a child row)
	// The selection is Claude Code's (agents view 2.1.337, `kp.syncRows`
	// and `clampFocus`): it follows its row by key while the row is
	// listed, wherever the row moves; selIdx is the row's index in the
	// listed rows (headers count) when it was last there. When the row
	// leaves the list (removed, archived, deleted elsewhere) the row now
	// at that index is selected, or the last row when the list got
	// shorter. selSeen is false until the selection was listed once (the
	// first session is selected then). selLoose is true from such a move
	// until the user selects or acts on a row: the selection then stays
	// at its index and follows no row, and a group header selected that
	// way offers no group action (Ctrl+X does nothing on it), so a
	// repeated Ctrl+X never reaches the next group.
	selIdx   int
	selSeen  bool
	selLoose bool
	// peekWant is the session whose peek data the app must load because
	// the selection moved by itself (TakePeekWanted).
	peekWant string
	prefs    Prefs
	// def are the hub-only defaults of new sessions; agents are the "@"
	// agent completions (agent.definitions.list).
	def       Defaults
	agents    []composer.Mention
	agentsSet bool
	// form is the /new form (mode "form").
	form *newForm
	// prefsDirty asks the app to store prefs (PrefsIntent) after a key.
	prefsDirty bool
	// visible are the session rows the last View drew (Alt+1..9).
	visible []string

	// Tab-expanded rows and their subagent trees (HUB-13).
	expanded map[string]bool
	trees    map[string][]childRow
	treeErr  map[string]string

	// mode is "" (the dispatch input or the peek reply has the focus),
	// "find" (the filter) or "rename" (a row's title, in place).
	mode   string
	find   *composer.Model
	filter string
	ren    *composer.Model
	renID  string
	renY   int // list line of the renamed row in the last View (-1: not drawn)
	nameW  int // the name column's width in the last View
	// renamed are names saved in the hub and not yet confirmed by an
	// overview: they win over the overview's name so a poll that left
	// before the save cannot put the old name back (Claude Code bumps
	// its roster generation for the same reason).
	renamed map[string]pendingName
	// confirm is a pending confirmation (archive a whole group).
	confirm *confirmation
	pick    *picker // the /model, /effort or /fast chooser
	// helpOpen shows every hub key in place of the list (F1); shortcuts
	// shows Claude Code's shortcut grid in place of the footer (?).
	helpOpen  bool
	shortcuts bool
	// flash marks rows that just entered Needs input (240 ms) or
	// Completed with a failure (400 ms) (HUB-14); polls counts the overviews seen (the first
	// never flashes).
	flash map[string]flashMark
	polls int
	// seeded: the rows are Seed's.
	seeded bool
	// frame and memo: what a frame computes once (frameMemo) and the
	// pure text answers kept between frames (textMemo).
	frame frameMemo
	memo  textMemo
	// loading is true until the first overview arrives.
	loading bool
	err     string
	polled  time.Time
	fallbk  bool // overview built from session.list

	// in is the dispatch input and rep the peek reply: both are the
	// conversation's composer (multi-line, paste, undo, word and line
	// editing), without history, menus or shell mode.
	// peekHid is the notice the open peek hides (hiddenByPeek).
	peekHid statusline.Notice
	in      *composer.Model
	rep     *composer.Model
	// notes is the one-line notice under the input (errors, results,
	// "x again" arms): a queue with Claude Code's notification timing
	// (agents-panel-live.md §7). now is the clock of the last Update-path
	// call, for notices filed without one.
	notes statusline.Notices
	now   time.Time
	// inW and repW are the widths the inputs were last drawn at (Up/Down
	// decide between the caret and the list with them).
	inW, repW int
	// cur is the terminal cursor of the last View, for Cursor.
	cur struct {
		w, h, x, y int
		ok         bool
	}

	peekOpen bool
	peekID   string
	peek     *PeekData
	result   string

	// The Ctrl+X arm (Claude Code's deleteConfirm): stopID is the armed
	// row, or stopSec the armed group header (every row in it); stopRan
	// is true when the first press stopped a running turn. The armed
	// rows say `ctrl+x again to remove` until stopAt+stopArm.
	// stopGrp is the group the armed row was listed under when armed:
	// it stays there while armed, even when the first press stopped its
	// turn (Claude Code keeps the armed row's group and sort key), and
	// moves to Completed, the selection with it, when the arm ends.
	stopID  string
	stopSec string
	stopAt  time.Time
	stopRan bool
	stopGrp Group
	// escAt is when a first Esc on a typed task was pressed (Claude
	// Code 2.1.341: the footer reads `esc again to clear` for 800 ms, a
	// second Esc within them clears it, any other key forgets the first).
	escAt time.Time
	// gone is the session the view was opened from once the user
	// removed it (RemovedOwn).
	gone string
	// findPrev is the selection before Ctrl+F: Esc brings it back.
	findPrev string
	ctrlC    time.Time

	// Peek decisions (HUB-09): comment is true while the reply is a
	// comment for the first approval (c); armed is the option a first
	// press armed on a high-risk request; qPick the option number picked
	// for the first question (HUB-08).
	comment bool
	armed   int
	qPick   int
	grants  bool // the daemon offers grant scopes (permission_grants)

	starting map[string]time.Time // dispatched sessions not yet in an overview

	// retype are the rows whose first real name is being typed over
	// their old label (Claude Code's retype animation, retype.go).
	retype map[string]*retyping
	// out is the open output view of a shell job (output.go); back is
	// the row the user last returned from (it reads `enter to return`).
	out  *outputView
	back string
	// drafts and refused keep each row's unsent reply and the refusal
	// under it (Claude Code keeps both per row).
	drafts  map[string]string
	refused map[string]string
}

// New builds the hub.
func New(o Options) *Hub {
	h := &Hub{o: o, entries: map[string]*Entry{}, loading: true, starting: map[string]time.Time{},
		in: nil, rep: newInput(), find: newInput(), ren: newInput(), inW: 80, repW: 76,
		prefs: o.Prefs, flash: map[string]flashMark{}, expanded: map[string]bool{}, trees: map[string][]childRow{}, treeErr: map[string]string{}, renY: -1, armed: -1,
		retype: map[string]*retyping{}, drafts: map[string]string{}, refused: map[string]string{}}
	h.sel = o.CameFrom
	h.def = Defaults{Isolate: "worktree"}
	h.in = composer.New(composer.Options{
		DrawCaret:          true, // the caret is a reverse cell, as Claude Code 2.1.341 draws it (plan A3)
		PlainPromptGap:     true, // "❯ describe a task…" (2.1.351, live)
		MentionSelectFirst: true,
		Commands:           func() []composer.MenuItem { return h.menuItems() },
		SlashByName:        true,
		IsCommand: func(name string) bool {
			_, ok := h.menuCommand(name)
			return ok || hubCommandNames[name]
		},
		ShellUnavailable: func() string {
			if h.o.CanShell {
				return ""
			}
			return "! shell jobs need daemon support (user_shell)"
		},
	})
	return h
}

// hubCommandNames are sxh's own defaults commands of the dispatch input
// (HUB-10): typed, they change what new sessions start with; the "/"
// menu lists Claude Code's commands only.
var hubCommandNames = map[string]bool{"mode": true, "isolate": true, "new": true}

// SetAgents gives the "@" completion its agents (agent.definitions.list).
// A menu already open on "@" gets them at once.
func (h *Hub) SetAgents(list []composer.Mention) {
	h.agents, h.agentsSet = list, true
	h.syncMentions()
}

// SetNewSessionModel names what new sessions start with once the model
// list is read: a view opened before it (`sxh agents`) had no model and
// its header read `New sessions: default model` for good. What the view
// was opened with, or its user chose, stays.
func (h *Hub) SetNewSessionModel(model, effort string, models []PickModel) {
	if h.o.Model == "" {
		h.o.Model = model
		if h.o.Effort == "" {
			h.o.Effort = effort
		}
	}
	if len(h.o.Models) == 0 {
		h.o.Models = models
	}
}

// SetLive says whether the global event feed drives the refreshes
// (HUB-17): the counts line then drops `refreshing every 2s`.
func (h *Hub) SetLive(on bool) { h.o.Live = on }

// WantsAgents reports that the agent list was not read yet.
func (h *Hub) WantsAgents() bool { return !h.agentsSet }

// Defaults returns the hub-only defaults of new sessions.
func (h *Hub) Defaults() Defaults { return h.def }

// workspaces are the known workspaces: the hub's, then the sessions'.
func (h *Hub) workspaces() []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" || seen[filepath.Clean(p)] {
			return
		}
		seen[filepath.Clean(p)] = true
		out = append(out, filepath.Clean(p))
	}
	add(h.o.Workspace)
	var rest []string
	for _, e := range h.entries {
		rest = append(rest, e.WorkspacePath)
	}
	sort.Strings(rest)
	for _, p := range rest {
		add(p)
	}
	return out
}

// syncMentions fills the "@" menu of the dispatch input: agents
// (`@agent-<name>`, read by the daemon's mention handling) and workspaces (the
// session starts there).
func (h *Hub) syncMentions() {
	q, ok := h.in.MentionQuery()
	if !ok {
		return
	}
	lq := strings.ToLower(q)
	var items []composer.Mention
	for _, a := range h.agents {
		if strings.Contains(strings.ToLower(a.Value), lq) || strings.Contains(strings.ToLower(a.Label), lq) {
			items = append(items, a)
		}
	}
	for _, ws := range h.workspaces() {
		if strings.Contains(strings.ToLower(ws), lq) {
			items = append(items, composer.Mention{Kind: composer.MentionFile, Value: ws, Description: "workspace: start the session there"})
		}
	}
	if len(items) == 0 {
		items = []composer.Mention{{Kind: composer.MentionNote, Label: "no agent or workspace matches"}}
	}
	h.in.SetMentions(composer.MentionResults{Query: q, Items: items, Total: len(items)})
}

// menuOpen reports the dispatch input's completion menu.
func (h *Hub) menuOpen() bool {
	return !h.peekOpen && h.mode == "" && h.confirm == nil && !h.helpOpen && h.in.MenuOpen()
}

// flashMark is a row flash: until when, in which colour.
type flashMark struct {
	until time.Time
	tok   theme.Token
}

// confirmation is a question shown in the hint row; Enter or y runs it.
type confirmation struct {
	text   string
	run    func() tea.Cmd
	no     func() tea.Cmd // n: the other choice (nil: n cancels)
	cancel func()         // after a cancel
}

// newInput builds a hub input: the composer with no history file, no
// slash or mention sources, and "!" refused (HUB-19).
func newInput() *composer.Model {
	return composer.New(composer.Options{DrawCaret: true, PlainPromptGap: true, ShellUnavailable: func() string { return "! shell jobs are not available in the hub yet" }})
}

// input returns the focused input: the title being renamed, the filter,
// the reply while the peek is open, else the dispatch input.
func (h *Hub) input() *composer.Model {
	switch {
	case h.mode == "rename":
		return h.ren
	case h.mode == "find":
		return h.find
	case h.peekOpen:
		return h.rep
	}
	return h.in
}

// Input returns the dispatch input's raw text (tests, the app).
func (h *Hub) Input() string { return h.in.Value() }

// Reply returns the peek reply's raw text.
func (h *Hub) Reply() string { return h.rep.Value() }

// typing reports whether the focused input holds text: printable keys
// are then text, and Enter sends it.
func (h *Hub) typing() bool {
	if h.mode != "" {
		return true // the filter and a title take every printable key
	}
	if h.peekOpen {
		return !h.rep.Empty()
	}
	return !h.in.Empty()
}

// SetCameFrom marks the session the user just left.
func (h *Hub) SetCameFrom(id, title string) {
	h.o.CameFrom, h.o.CameFromTitle = id, title
	h.back = ""
	if id != "" {
		h.selectKey(id)
	}
}

// Options returns the hub options.
func (h *Hub) Options() Options { return h.o }

// Polled is the time of the last overview.
func (h *Hub) Polled() time.Time { return h.polled }

// SetOverview replaces the rows with a fresh overview (err != "" keeps the
// previous rows and shows the error). fallback marks session.list data.
func (h *Hub) SetOverview(entries []Entry, err string, at time.Time, fallback bool) {
	h.polled, h.now = at, at
	if err != "" {
		h.err = err
		h.loading = false
		return
	}
	h.err, h.loading, h.fallbk, h.seeded = "", false, fallback, false
	prev := map[string]Group{}
	for id, e := range h.entries {
		prev[id] = h.groupOf(e)
	}
	next := make(map[string]*Entry, len(entries))
	var held *Entry
	if h.o.ClearedHeld != "" {
		for i := range entries {
			if entries[i].SessionID == h.o.ClearedHeld {
				held = &entries[i]
			}
		}
	}
	for i := range entries {
		e := entries[i]
		if held != nil && e.SessionID == h.o.CameFrom && neverPrompted(&e) {
			// The old conversation's row, for the session that replaced it.
			old := *held
			old.SessionID, old.AttachedClients, old.Cleared, old.ClearedFrom = e.SessionID, e.AttachedClients, false, ""
			old.SessionStatus = e.SessionStatus
			e = old
		}
		if e.Status == StatusArchived || strings.EqualFold(e.SessionStatus, "ARCHIVED") {
			continue
		}
		if e.Kind == "subagent" {
			continue // children show on their root row (HUB-13)
		}
		if e.HubHolder || (h.o.Holder != "" && e.SessionID == h.o.Holder) {
			// The session behind a root hub is not a job (HUB-27):
			// Claude Code's agents view has no session of its own.
			continue
		}
		if e.SessionID == h.gone || (e.Removed && e.AttachedClients == 0 && !h.mine(e.SessionID)) {
			// Removed from an agents view while attached (Ctrl+X twice
			// on it): Claude Code 2.1.341 lists it no more, and the
			// conversation stays resumable.
			continue
		}
		if e.Cleared && e.AttachedClients == 0 && !h.mine(e.SessionID) {
			// A /clear replaced it: Claude Code 2.1.341's agents view
			// keeps one row for the session (live, cc-clear-hub), the
			// old conversation stays in /resume.
			continue
		}
		delete(h.starting, e.SessionID)
		e.fresh = h.o.Intent && !fallback && neverPrompted(&e)
		if h.unlisted(&e) {
			continue
		}
		e.working = h.o.Working && !fallback
		e.awaiting = h.o.Moved && !h.o.Root && e.SessionID == h.o.CameFrom && !e.fresh && e.Status == StatusIdle && e.TurnID != ""
		if at, ok := h.o.MovedEarlier[e.SessionID]; ok && e.SessionID != h.o.CameFrom && !e.fresh && e.Status == StatusIdle &&
			e.TurnID != "" && e.AttachedClients == 0 && !lastActive(&e).After(at.Add(movedSlack)) {
			// Nothing happened in it since: it still waits for its user.
			e.awaiting = true
		}
		if shellRunning(&e) {
			// When the hub saw the job's output change (spinning): a
			// job seen for the first time counts from its own times.
			e.shellSeen = e.Shell.OutputAt
			if e.shellSeen.IsZero() {
				e.shellSeen = e.Shell.StartedAt
			}
			if old := h.entries[e.SessionID]; old != nil && shellRunning(old) && old.Shell.ShellID == e.Shell.ShellID {
				e.shellSeen = at
				if old.Shell.OutputAt.Equal(e.Shell.OutputAt) && old.Shell.LastLine == e.Shell.LastLine {
					e.shellSeen = old.shellSeen
				}
			}
		}
		if old := h.entries[e.SessionID]; old != nil && old.ShellJob {
			// A job this view started stays a job: an overview read
			// while the daemon was still starting it (the session
			// made, the job not yet marked) does not say so, and Enter
			// on its row then opened the session instead of the job's
			// output (TestHubJobOutputViewLikeClaudeCode on a busy
			// machine).
			e.ShellJob = true
		}
		next[e.SessionID] = &e
	}
	for id, t := range h.starting {
		if old := h.entries[id]; old != nil {
			next[id] = old
		} else {
			next[id] = &Entry{SessionID: id, Status: StatusStarting, Activity: startingText, CreatedAt: t}
		}
	}
	for id, p := range h.renamed {
		e := next[id]
		switch {
		case e == nil, e.Name == p.name, !p.until.IsZero() && !at.Before(p.until):
			delete(h.renamed, id)
		default:
			e.Name, e.NameSource = p.name, "user"
		}
	}
	if h.o.Intent && h.o.Motion == anim.MotionFull {
		// A row's first real name is typed over its label (Claude
		// Code's retype animation), once per row.
		for id, e := range next {
			old := h.entries[id]
			if old == nil || named(old) || !named(e) || old.Status == StatusStarting && old.Intent == "" {
				continue
			}
			if r := h.retype[id]; r != nil && r.done {
				continue
			}
			h.retype[id] = &retyping{old: h.intentLabelOf(old), at: at}
		}
	}
	for id := range h.retype {
		if next[id] == nil {
			delete(h.retype, id)
		}
	}
	for id := range h.drafts {
		if next[id] == nil {
			delete(h.drafts, id)
		}
	}
	for id := range h.refused {
		if next[id] == nil {
			delete(h.refused, id)
		}
	}
	h.entries = next
	h.polls++
	h.noteBands()
	// HUB-14: a row entering Needs input flashes for 240 ms, one that
	// lands in Completed with a failure for 400 ms; never on the first overview or with reduced motion (screen
	// readers use the linear output, which has no hub).
	if h.polls > 1 && h.o.Motion == anim.MotionFull {
		for id, e := range next {
			g := h.groupOf(e)
			if p, ok := prev[id]; ok && p == g {
				continue
			}
			switch {
			case g == GroupNeedsYou:
				h.flash[id] = flashMark{until: at.Add(240 * time.Millisecond), tok: theme.Warning}
			case e.Status == StatusFailed:
				h.flash[id] = flashMark{until: at.Add(400 * time.Millisecond), tok: theme.Error}
			}
		}
	}
	for id, f := range h.flash {
		if next[id] == nil || !at.Before(f.until) {
			delete(h.flash, id)
		}
	}
	for id := range h.expanded {
		if next[id] == nil {
			delete(h.expanded, id)
			delete(h.trees, id)
		}
	}
	h.warnShared()
	h.syncSel()
}

// Seed shows the rows of an overview the client read before the hub
// opened (OWN-121): the list is on the first frame, as Claude Code's
// agents view draws its rows with its first frame, and the overview
// that follows is the first one for everything that compares two
// overviews (the flashes, the notifications).
func (h *Hub) Seed(entries []Entry, at time.Time, fallback bool) {
	h.SetOverview(entries, "", at, fallback)
	h.polls = 0
	h.bandNotes = bandNoteState{}
	h.seeded = true
}

// Seeded reports rows that came from Seed and no overview since.
func (h *Hub) Seeded() bool { return h.seeded }

// warnShared shows, once per workspace, that several live sessions edit
// it (HUB-10; the rows carry a `shared` chip).
func (h *Hub) warnShared() {
	n := h.liveByWorkspace()
	var list []string
	for ws, c := range n {
		if c > 1 && !slices.Contains(h.prefs.Warned, ws) {
			list = append(list, ws)
		}
	}
	if len(list) == 0 {
		return
	}
	sort.Strings(list)
	ws := list[0]
	h.prefs.Warned = append(h.prefs.Warned, ws)
	h.prefsDirty = true
	h.notes.Add(statusline.Notice{Key: noteShared, Priority: statusline.NoticeHigh,
		Text: itoa(n[ws]) + " sessions edit the same workspace (" + term.ElidePath(ws, 40) + ") · /isolate worktree keeps the next ones apart"}, h.now)
}

// Dispatched records a session created from the dispatch input; it shows
// in Running as `starting` until the next overview has it (HUB-10).
// intent is the prompt or the command when it differs from the title.
func (h *Hub) Dispatched(id, title string, at time.Time, intent ...string) {
	h.starting[id] = at
	e := &Entry{SessionID: id, Name: title, Intent: title, Status: StatusStarting, Activity: startingText, CreatedAt: at, LastActivityAt: at}
	if len(intent) > 0 && intent[0] != "" {
		e.Intent = strings.Join(strings.Fields(intent[0]), " ")
	}
	h.entries[id] = e
	h.selectKey(id)
	if !at.IsZero() {
		h.now = at
	}
	h.notes.Remove(noteProgress, h.now)
}

// DispatchedJob marks a dispatched row as a `!` job before sxh-daemon
// lists it: Enter opens its output and a reply is its input from the
// first moment, as in Claude Code (HUB-30).
func (h *Hub) DispatchedJob(id string) {
	if e := h.entries[id]; e != nil && e.Status == StatusStarting {
		e.ShellJob = true
	}
}

// DispatchFailed puts the text back with the error (HUB-10).
func (h *Hub) DispatchFailed(text, err string, shell ...bool) {
	if h.in.Empty() {
		h.in.SetValue(text)
		if len(shell) > 0 && shell[0] {
			h.in.SetShellMode(true)
		}
	} else {
		h.in.KillRing().Push(text) // the user typed on: ctrl+y brings it back
		err += " (ctrl+y restores the text)"
	}
	h.notes.Add(statusline.Notice{Key: noteDispatchErr, Text: "not dispatched: " + err, Priority: statusline.NoticeHigh,
		Invalidates: []string{noteProgress}, Fold: newest}, h.now)
}

// newest folds a notice into the one with its key: the newer text wins.
func newest(_, n statusline.Notice) statusline.Notice { return n }

// SetPeek shows peek data (ignored when the peek moved on).
func (h *Hub) SetPeek(d PeekData) {
	if !h.peekOpen || d.SessionID != h.peekID {
		return
	}
	if h.peek == nil || len(h.peek.Approvals) == 0 || len(d.Approvals) == 0 || h.peek.Approvals[0].ID != d.Approvals[0].ID {
		h.comment, h.armed = false, -1
	}
	if h.peek == nil || len(h.peek.Questions) == 0 || len(d.Questions) == 0 || h.peek.Questions[0].ID != d.Questions[0].ID {
		h.qPick = 0
	}
	h.peek = &d
}

// ReplyDone reports the result of a reply or a decision from the peek.
func (h *Hub) ReplyDone(text string, err error, sentText string) {
	if err != nil {
		if sentText != "" {
			if h.rep.Empty() {
				h.rep.SetValue(sentText)
			} else {
				h.rep.KillRing().Push(sentText)
			}
		}
		h.result = "not sent: " + err.Error()
		return
	}
	h.result = text
}

// ReplyRefused reports that a shell job refused a reply because it is
// over: the text stays in the reply and Claude Code's line shows under
// it. gone: sxh-daemon no longer keeps the job's output (it was stopped,
// or ended five minutes ago), which Claude Code answers with `Output no
// longer available`; else `That session isn't running`.
func (h *Hub) ReplyRefused(sessionID, text string, gone bool) {
	h.refused[sessionID] = jobNotRunning
	if gone {
		h.refused[sessionID] = outputGoneText
	}
	if h.peekOpen && h.peekID == sessionID {
		if h.rep.Empty() {
			h.rep.SetValue(text)
		}
		h.result = ""
		return
	}
	h.drafts[sessionID] = text
}

// Toast files a result notice under the input at now: it waits for the
// notice on screen, then shows for Claude Code's 8 s (HRo).
func (h *Hub) Toast(s string, now time.Time) {
	h.now = now
	h.result_(s)
}

// Stopped reports a stopped turn. While the Ctrl+X that stopped it is
// still armed, the arm restarts and the row reads `stopped · ctrl+x again
// to remove` for its 2 s (Claude Code's justKilled confirm); otherwise it
// is a plain result.
func (h *Hub) Stopped(id string, now time.Time) {
	h.now = now
	if h.stopID != id || h.stopSec != "" || now.Sub(h.stopAt) >= stopArm {
		h.result_("stopped")
		return
	}
	h.stopAt, h.stopRan = now, true
}

// Removed drops rows the app just deleted (Ctrl+X twice): they leave the
// list at once instead of at the next overview. The daemon deletes a
// session with its subagent descendants (session.delete deleted_ids), so
// rows whose parent or root is gone, and the expanded subagent tree of a
// removed row, leave with it even when the daemon did not list them.
func (h *Hub) Removed(ids ...string) {
	gone := map[string]bool{}
	for _, id := range ids {
		gone[id] = true
	}
	for changed := true; changed; {
		changed = false
		for id, e := range h.entries {
			if !gone[id] && (gone[e.ParentSessionID] || gone[e.RootSessionID]) {
				gone[id], changed = true, true
			}
		}
	}
	for id := range gone {
		delete(h.entries, id)
		delete(h.starting, id)
		delete(h.expanded, id)
		delete(h.trees, id)
		delete(h.treeErr, id)
	}
	for root, rows := range h.trees {
		kept := rows[:0]
		for _, r := range rows {
			if !gone[r.e.SessionID] && !gone[r.e.ParentSessionID] {
				kept = append(kept, r)
			} else {
				gone[r.e.SessionID] = true
			}
		}
		h.trees[root] = kept
	}
	h.syncSel()
}

// armed_ reports a live Ctrl+X arm at now.
func (h *Hub) armed_(now time.Time) bool {
	return (h.stopID != "" || h.stopSec != "") && now.Sub(h.stopAt) < stopArm
}

// disarm drops the Ctrl+X arm.
func (h *Hub) disarm() { h.stopID, h.stopSec, h.stopRan = "", "", false }

// keyName is the first key bound to a hub action (rebindings included),
// for hints: `ctrl+x again to remove`.
func keyName(env dialogs.Env, a keymap.Action) string {
	if env.Keys != nil {
		if k := env.Keys.KeysFor(Context, a); len(k) > 0 {
			return k[0]
		}
	}
	for _, b := range hubBindings {
		if b.a == a && len(b.keys) > 0 {
			return b.keys[0]
		}
	}
	return ""
}

// armText is the activity an armed row shows instead of its own:
// `ctrl+x again to remove` (`stopped · …` after a stopped turn).
func (h *Hub) armText(env dialogs.Env, r listRow, now time.Time) string {
	if r.kind != rowSession || !h.armed_(now) {
		return ""
	}
	switch {
	case h.stopSec == "" && r.e.SessionID == h.stopID:
	case h.stopSec != "" && r.sec == h.stopSec && r.e.Status != StatusStarting:
	default:
		return ""
	}
	t := keyName(env, ActStop) + " again to remove"
	if h.stopRan && h.stopSec == "" {
		t = "stopped " + env.Glyphs.Sep + " " + t
	}
	return t
}

// minTask is the shortest task the hub dispatches (Claude Code: four
// characters after trimming; a `!` command has no minimum) and tooShort
// the hint for a shorter one.
const (
	minTask  = 4
	tooShort = "Too short. Describe the task"
)

// startingText is the activity of a dispatched row until the first
// overview has it (Claude Code: `starting…`).
const startingText = "starting…"

// Hub notice keys and lifetimes.
const (
	noteArm      = "arm"      // "ctrl+x again to remove": as long as the arm
	noteExit     = "exit"     // "Press Ctrl-C again to exit": the double press
	noteProgress = "progress" // "dispatching…", "renaming…": until the result
	noteShared   = "shared"   // the shared-workspace warning
	// noteDispatchErr folds: a newer failure replaces an older one.
	noteDispatchErr = "dispatch-failed"

	stopArm   = 2 * time.Second        // Claude Code's deleteConfirm disarm
	exitArm   = 800 * time.Millisecond // the Ctrl-C double press
	untilDone = time.Hour              // a long notice: gives way, then returns
)

// say shows feedback on the key just pressed (Claude Code files such
// notices immediate: it replaces the one on screen; 8 s).
func (h *Hub) say(text string) { h.sayFor(text, text, 0) }

// sayFor is say with a key and a lifetime (0 = 8 s).
func (h *Hub) sayFor(key, text string, d time.Duration) {
	if text == "" {
		return
	}
	h.notes.Add(statusline.Notice{Key: key, Text: text, Timeout: d, Invalidates: []string{noteArm, noteExit}}, h.now)
}

// result_ queues the result of an earlier action: it waits its turn
// (high priority) and ends a progress notice or an arm.
func (h *Hub) result_(text string) {
	if text == "" {
		return
	}
	h.notes.Add(statusline.Notice{Key: text, Text: text, Priority: statusline.NoticeHigh, Invalidates: []string{noteProgress, noteArm, noteExit}}, h.now)
}

// progress shows a notice that lasts until the result arrives.
func (h *Hub) progress(text string) {
	h.notes.Add(statusline.Notice{Key: noteProgress, Text: text, Priority: statusline.NoticeMedium, Timeout: untilDone}, h.now)
}

// unsay drops the notices when the user types or answers (Claude Code
// clears the agents view hint and error when the query changes); a
// progress notice stays until its result.
func (h *Hub) unsay() {
	h.notes.Filter(func(n statusline.Notice) bool { return n.Key == noteProgress }, h.now)
}

// noticeTakesFooter reports a notice on screen that stands in the
// footer's row, as Claude Code's hint and error lines do. A progress
// notice (`dispatching…`, sxh's own, it lasts until its result) keeps
// the footer under it.
func (h *Hub) noticeTakesFooter(now time.Time) bool {
	n, ok := h.notes.At(now)
	return ok && n.Text != "" && n.Key != noteProgress && !h.hiddenByPeek(n)
}

// hiddenByPeek reports the notice that was on screen when the peek
// opened, while the peek is open: its row is the peek's key hints.
func (h *Hub) hiddenByPeek(n statusline.Notice) bool {
	return h.peekOpen && h.peekHid.Text != "" && n.Key == h.peekHid.Key && n.Text == h.peekHid.Text
}

// Notice is the notice shown under the input at now ("" when none).
func (h *Hub) Notice(now time.Time) string {
	n, _ := h.notes.At(now)
	if h.hiddenByPeek(n) {
		return ""
	}
	return n.Text
}

// Selected returns the selected session id.
func (h *Hub) Selected() string {
	h.syncSel()
	return h.sel
}

// composing reports a task being typed in the dispatch input, shell mode
// (`!`) included. Claude Code then marks no row (Enter creates a session,
// it opens none): the selected row only keeps its name undimmed, and the
// arrow keys stay with the text (capture 337-cc-typing-rows).
func (h *Hub) composing() bool {
	return !h.peekOpen && h.mode == "" && !h.in.Empty()
}

// marked reports whether the row key shows the selection marker.
func (h *Hub) marked(key string) bool { return key == h.sel && !h.composing() }

// selectKey selects a row because the user chose it (a key, a dispatch,
// the session they came from): the selection follows that row again, and
// a Ctrl+X arm on another row ends (Claude Code disarms when the focus
// leaves the armed row).
func (h *Hub) selectKey(key string) {
	if key != h.sel {
		h.disarm()
	}
	h.sel, h.selLoose = key, false
	if key == "" {
		h.selSeen = false
	}
}

// follow makes the selection follow its row again after it was placed by
// index (selLoose): the user acted on the row.
func (h *Hub) follow() { h.selLoose = false }

// syncSel keeps the selection on a listed row after the list changed
// (Claude Code's syncRows, then clampFocus). A selection that is listed
// follows its row; one that never was listed goes to the first session;
// one whose row left takes the row at the same index, the last row when
// there is none. With the peek open the peek follows a session row and
// closes on a group header (Claude Code closes the preview there). A
// reply typed for the row that left goes to no other session: the box
// closes and the first row is selected (Claude Code 2.1.354, live,
// capture cc-2.1.354/agents-reply-row-gone).
func (h *Hub) syncSel() []listRow {
	rows := h.listRows()
	if len(rows) == 0 {
		return rows // nothing listed (loading, or no match): keep the key
	}
	i := indexKey(rows, h.sel)
	switch {
	case i >= 0 && !h.selLoose:
		h.selIdx, h.selSeen = i, true
		return rows
	case i < 0 && !h.selSeen:
		h.sel, h.selLoose = firstSession(rows), false
		h.selIdx, h.selSeen = indexKey(rows, h.sel), true
		return rows
	}
	if i < 0 && h.peekOpen && !h.rep.Empty() {
		h.disarmOther(rows[0].key)
		h.stashReply() // for when the row is listed again
		h.peekOpen, h.peek, h.result = false, nil, ""
		h.comment, h.qPick, h.armed = false, 0, -1
		h.sel, h.selLoose, h.selIdx = rows[0].key, false, 0
		return rows
	}
	// The row left the list, or the selection is at its index since an
	// earlier one did.
	n := min(max(h.selIdx, 0), len(rows)-1)
	h.selIdx = n
	if rows[n].key == h.sel {
		return rows
	}
	h.disarmOther(rows[n].key)
	h.sel, h.selLoose = rows[n].key, true
	if !h.peekOpen {
		return rows
	}
	if rows[n].kind == rowHeader {
		h.peekOpen, h.peek, h.result = false, nil, ""
		h.comment, h.qPick, h.armed = false, 0, -1
		h.rep.Clear()
		return rows
	}
	if id := rows[n].e.SessionID; id != h.peekID {
		h.peekID, h.peek, h.result = id, nil, ""
		h.comment, h.qPick, h.armed = false, 0, -1
		h.rep.Clear()
		h.peekWant = id
		h.markSeen(id)
	}
	return rows
}

// disarmOther ends a Ctrl+X arm that is not on the row key.
func (h *Hub) disarmOther(key string) {
	if h.stopSec != "" && headerKey+h.stopSec != key || h.stopSec == "" && h.stopID != "" && h.stopID != key {
		h.disarm()
	}
}

// TakePeekWanted returns, once, the session whose peek the app must load
// because the selection moved to it by itself (the peeked row left the
// list); "" when there is none.
func (h *Hub) TakePeekWanted() string {
	id := h.peekWant
	h.peekWant = ""
	if !h.peekOpen || id != h.peekID {
		return ""
	}
	return id
}

// PeekOpen reports the peeked session ("" when closed).
func (h *Hub) PeekOpen() string {
	if !h.peekOpen {
		return ""
	}
	return h.peekID
}

// Entry returns a row.
func (h *Hub) Entry(id string) *Entry { return h.entries[id] }

// MarkSeen records that the user looked at a session (the stored seen
// markers, HUB-18; grouping no longer depends on them).
func (h *Hub) MarkSeen(id string) { h.markSeen(id) }

// Prefs returns the hub choices to store.
func (h *Hub) Prefs() Prefs { return h.prefs }

// TakePrefsDirty reports (once) that the prefs changed since the last call.
func (h *Hub) TakePrefsDirty() bool {
	d := h.prefsDirty
	h.prefsDirty = false
	return d
}

// Counts returns the group sizes: awaiting input, working, completed.
func (h *Hub) Counts() (awaiting, working, completed int) {
	for _, e := range h.entries {
		switch h.groupOf(e) {
		case GroupNeedsYou:
			awaiting++
		case GroupRunning:
			working++
		default:
			completed++
		}
	}
	return
}

// Animating reports whether a visible row spins at now (HUB-15).
func (h *Hub) Animating(now time.Time) bool {
	if h.o.Motion != anim.MotionFull {
		return false
	}
	for _, e := range h.entries {
		if spinning(e, now) {
			return true
		}
	}
	return false
}

// spinning reports a row whose spinner turns (HUB-15): a running turn
// with activity in the last freshFor, or a row still starting (Claude
// Code spins a session until its process is up).
func spinning(e *Entry, now time.Time) bool {
	if e.Status == StatusStarting || jobStarting(e, now) {
		return true
	}
	if shellRunning(e) {
		// Claude Code samples a job's output every 2 s and turns the
		// spinner for the period in which the output changed: a job that
		// prints keeps spinning, a silent one holds a steady ✻. The hub
		// polls a running job at that period (PollEvery) and counts from
		// when it saw the change.
		at := e.shellSeen
		if at.IsZero() {
			at = e.LastActivityAt
		}
		return !at.IsZero() && now.Sub(at) < shellFreshFor
	}
	if e.Busy || e.BackgroundShells > 0 {
		// Claude Code's worker status busy (background agents or
		// teammates at work) or shell (background shells or monitors
		// running): the row's glyph spins.
		return e.Status != StatusFailed && e.Status != StatusInterrupted && !stopped(e)
	}
	return e.Status == StatusRunning && !e.LastActivityAt.IsZero() && now.Sub(e.LastActivityAt) < freshFor
}

// NextFrame is the next spinner boundary or the end of a row flash (zero
// when nothing animates).
func (h *Hub) NextFrame(now time.Time) time.Time {
	var next time.Time
	if h.Animating(now) {
		next = anim.NextBoundary(time.Time{}, now, spinStep)
	}
	for _, f := range h.flash {
		if now.Before(f.until) && (next.IsZero() || f.until.Before(next)) {
			next = f.until
		}
	}
	if t := h.notes.Deadline(now); !t.IsZero() && (next.IsZero() || t.Before(next)) {
		next = t
	}
	if t := h.retypeNext(now); !t.IsZero() && (next.IsZero() || t.Before(next)) {
		next = t
	}
	if h.armed_(now) {
		if t := h.stopAt.Add(stopArm); next.IsZero() || t.Before(next) {
			next = t
		}
	}
	if h.escArmed(now) {
		if t := h.escAt.Add(escClearFor); next.IsZero() || t.Before(next) {
			next = t
		}
	}
	return next
}

// escClearFor is how long a first Esc on a typed task waits for the
// second (Claude Code 2.1.341, live: `esc again to clear` leaves after
// about 800 ms and the next Esc is a first one again).
const escClearFor = 800 * time.Millisecond

// escArmed reports a first Esc on a typed task still waiting for the
// second.
func (h *Hub) escArmed(now time.Time) bool {
	return !h.escAt.IsZero() && now.Sub(h.escAt) < escClearFor
}

// ---- Dialog ----

func (h *Hub) ID() string                   { return ID }
func (h *Hub) Placement() dialogs.Placement { return dialogs.Screen }
func (h *Hub) Modal() bool                  { return true }

// Contexts: the hub's keys, then the conversation composer's remappable
// editing keys (newline, undo, redo, expand paste) for the inputs.
func (h *Hub) Contexts() []keymap.Context {
	if h.menuOpen() {
		return []keymap.Context{keymap.Autocomplete, Context, keymap.Composer}
	}
	return []keymap.Context{Context, keymap.Composer}
}
func (h *Hub) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }
func (h *Hub) Height(env dialogs.Env, w int) int             { return 0 }

func printableKey(key string) string {
	switch key {
	case "space":
		return " "
	case "x":
		return "x"
	case "?":
		return "?"
	case "tab":
		return "" // Tab never types: it shows a row's subagents
	}
	return ""
}

// keyPress builds the key press the composer expects for a named key the
// hub's keymap resolved first (home, end, right, up, down, alt+f).
func keyPress(key string) tea.KeyPressMsg {
	var mod tea.KeyMod
	if strings.HasPrefix(key, "alt+") {
		mod, key = tea.ModAlt, strings.TrimPrefix(key, "alt+")
	}
	codes := map[string]rune{"home": tea.KeyHome, "end": tea.KeyEnd, "right": tea.KeyRight, "left": tea.KeyLeft,
		"up": tea.KeyUp, "down": tea.KeyDown}
	if c, ok := codes[key]; ok {
		return tea.KeyPressMsg{Code: c, Mod: mod}
	}
	return tea.KeyPressMsg{Code: []rune(key)[0], Mod: mod}
}

// edit hands a key to the focused input and shows what it reports.
func (h *Hub) edit(msg tea.KeyPressMsg) {
	c := h.input()
	r := c.HandleKey(msg)
	h.closeMenus()
	h.note(r)
}

// closeMenus closes the menus of the inputs that offer none (reply,
// filter, rename) and refreshes the dispatch input's "@" rows.
func (h *Hub) closeMenus() {
	if c := h.input(); c != h.in {
		c.CloseMenu()
		return
	}
	h.syncMentions()
}

// note shows a composer result's toast where the input's messages go.
func (h *Hub) note(r composer.Result) {
	if r.Toast == "" {
		return
	}
	if h.mode == "find" || h.mode == "rename" {
		r.Toast = "" // Claude Code's name field says nothing (no "ctrl+y to paste" hint)
	}
	if h.peekOpen && h.mode == "" {
		h.result = r.Toast
	} else {
		h.say(r.Toast)
	}
}

// vertical moves the caret one row inside a multi-row input and reports
// whether the input kept the key. A dispatch input of one row leaves
// Up/Down to the list; a reply that holds text keeps them (moving the
// selection would move the peek, and the reply with it).
func (h *Hub) vertical(dir int) bool {
	switch h.mode {
	case "find":
		return false // ↑/↓ move the filtered list
	case "rename":
		return true
	}
	c, w := h.in, h.inW
	if h.peekOpen {
		if h.rep.Empty() {
			return false
		}
		c, w = h.rep, h.repW
	}
	row, rows := c.CaretRow(w)
	if rows <= 1 && !h.peekOpen {
		return h.composing() // no row is marked while a task is typed
	}
	if (dir < 0 && row > 0) || (dir > 0 && row < rows-1) {
		key := "down"
		if dir < 0 {
			key = "up"
		}
		h.edit(keyPress(key))
	}
	return true // at the edge row: the key stays with the input
}

// HandleAction implements dialogs.Dialog.
func (h *Hub) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	h.now = env.Now
	if h.out != nil {
		return true, nil // the output view takes its keys raw (RawKey)
	}
	escClear := h.escArmed(env.Now)
	h.escAt = time.Time{}
	if h.pick != nil {
		h.pickerKey(key)
		return true, nil
	}
	if h.confirm != nil {
		return true, h.answerConfirm(a == ActOpen || a == ActDispOpen)
	}
	if h.helpOpen {
		// Any key closes the help.
		h.helpOpen = false
		if a == ActQuit {
			return true, emit(LeaveIntent{Quit: true, End: h.endOnExit(), Silent: true})
		}
		return true, nil
	}
	if h.mode == "form" {
		return true, h.formAction(a, key, nil)
	}
	if h.shortcuts {
		// ? again or Esc closes the grid; any other key closes it and
		// does its work.
		h.shortcuts = false
		if (a == ActHelp && key == "?") || a == ActBack || a == keymap.AppEscape || a == keymap.AppShortcuts {
			return true, nil
		}
	}
	if a == keymap.ComposerSubmit && h.menuOpen() {
		// The autocomplete context inherits the composer's keys, so Enter
		// arrives as composer:submit while a menu shows.
		a = ActOpen
	}
	typing := h.typing()
	if typing {
		if t := printableKey(key); t != "" {
			h.typeText(t)
			return true, nil
		}
	}
	if h.mode != "" {
		if done, cmd := h.modeAction(env, a, key); done {
			return true, cmd
		}
	}
	switch a {
	case keymap.AutocompleteAccept, keymap.AutocompletePrev, keymap.AutocompleteNext, keymap.AutocompleteDismiss:
		h.syncMentions()
		h.note(h.in.Do(string(a)))
		h.syncMentions()
		return true, nil
	case keymap.AppShortcuts:
		if typing {
			h.typeText("?")
			return true, nil
		}
		h.shortcuts = true
		return true, nil
	case keymap.ComposerNewline, keymap.ComposerUndo, keymap.ComposerRedo, keymap.ComposerExpandPaste:
		if h.peekOpen && h.peek != nil && len(h.peek.Approvals) > 0 && !typing && a == keymap.ComposerNewline {
			return true, nil
		}
		h.note(h.input().Do(string(a)))
		h.closeMenus()
		return true, nil
	case keymap.ComposerSubmit, keymap.ComposerQueueSubmit, keymap.ComposerStash, keymap.ComposerPasteImage,
		keymap.ComposerExternalEditor, keymap.HistoryPrev, keymap.HistoryNext, keymap.HistorySearchAction:
		return true, nil // the conversation's composer keys that the hub inputs do not offer
	case ActUp, ActDown:
		if h.vertical(map[keymap.Action]int{ActUp: -1, ActDown: 1}[a]) {
			return true, nil
		}
		if !h.peekOpen {
			h.unsay() // Claude Code: moving the selection takes a hint away
		}
		h.move(map[keymap.Action]int{ActUp: -1, ActDown: 1}[a])
		return true, h.peekFollow()
	case ActTop, ActBottom:
		if typing && (key == "home" || key == "end") {
			h.edit(keyPress(key)) // line start / end while there is text
			return true, nil
		}
		// Home / End select the first / last session (Alt+↑/↓ reach the
		// group headers).
		var keys []string
		for _, r := range h.listRows() {
			if r.kind != rowHeader {
				keys = append(keys, r.key)
			}
		}
		if len(keys) > 0 {
			if a == ActTop {
				h.selectKey(keys[0])
			} else {
				h.selectKey(keys[len(keys)-1])
			}
		}
		return true, h.peekFollow()
	case ActGroupUp, ActGroupDn:
		h.jumpGroup(a == ActGroupDn)
		return true, h.peekFollow()
	case ActOpen, ActDispOpen:
		if !h.peekOpen && !h.in.Empty() {
			return true, h.dispatch(a == ActDispOpen)
		}
		if h.peekOpen && !h.rep.Empty() {
			return true, h.sendReply(a == ActDispOpen)
		}
		if h.peekOpen && h.peek != nil && len(h.peek.Approvals) > 0 {
			return true, nil // decide with a/s/r, or → to attach
		}
		if h.peekOpen && h.peek != nil && len(h.peek.Questions) > 0 {
			if h.qPick > 0 {
				return true, h.answerPicked()
			}
			return true, nil // pick an option with its number, or → to attach
		}
		return true, h.attach()
	case ActAttach:
		if typing {
			h.edit(keyPress("right"))
			return true, nil
		}
		return true, h.attach()
	case ActOpenNth:
		if typing {
			h.edit(keyPress(key))
			return true, nil
		}
		n := int(key[len(key)-1] - '0')
		if n < 1 || n > len(h.visible) {
			h.say("no row " + itoa(n) + " on screen")
			return true, nil
		}
		h.selectKey(h.visible[n-1])
		return true, h.attach()
	case ActPeek:
		return true, h.togglePeek()
	case ActChildren:
		return true, h.toggleChildren()
	case ActStop:
		return true, h.stop(env.Now)
	case ActTerminate:
		return true, h.terminate()
	case ActFork:
		if typing {
			h.edit(keyPress(key)) // alt+f is a word forward while there is text
			return true, nil
		}
		e := h.selEntry()
		if e == nil || !env.HasGate("fork") {
			h.say("forking needs daemon fork support and a selected session")
			return true, nil
		}
		return true, emit(ForkIntent{SessionID: e.SessionID})
	case ActPin:
		return true, h.togglePin()
	case ActRename:
		return true, h.startRename()
	case ActMoveUp, ActMoveDown:
		return true, h.reorder(map[keymap.Action]int{ActMoveUp: -1, ActMoveDown: 1}[a])
	case ActGroupBy:
		// Claude Code: the selection follows its session into the other
		// view and a Ctrl+X arm ends.
		h.selRow()
		h.follow()
		h.disarm()
		if h.prefs.GroupBy == GroupByWorkspace {
			h.prefs.GroupBy = ""
		} else {
			h.prefs.GroupBy = GroupByWorkspace
		}
		h.prefsDirty = true
		return true, h.savePrefs()
	case ActFind:
		// Claude Code: the input becomes the name filter (`⌕ n:`) and
		// the first match is selected; Esc brings the selection back.
		if h.peekOpen {
			return true, nil
		}
		h.findPrev = h.Selected()
		h.mode = "find"
		h.unsay() // Claude Code: the find field takes a hint away (`Cleared · …`)
		// A task typed so far becomes the filter, as in Claude Code
		// (`enter to create · esc×2 to clear · ctrl+f to find`).
		q := strings.Join(strings.Fields(h.in.Value()), " ")
		if h.in.ShellMode() {
			q = ""
		}
		h.in.Clear()
		h.find.SetValue("n:" + q)
		h.setFilter("n:" + q)
		h.selectKey("")
		return true, nil
	case ActSessions:
		return true, emit(SessionsIntent{})
	case ActApprove:
		return true, emit(ApprovalsIntent{})
	case ActHelp:
		if key == "?" {
			h.shortcuts = true // Claude Code's shortcut grid
			return true, nil
		}
		h.helpOpen = true
		return true, nil
	case ActQuit:
		return true, emit(LeaveIntent{Quit: true, End: h.endOnExit(), Silent: true})
	case ActRefresh:
		return true, emit(RefreshIntent{})
	case ActBack, keymap.AppEscape:
		switch {
		case h.peekOpen && h.comment && !h.rep.Empty():
			h.rep.Clear()
		case h.peekOpen && (h.comment || h.qPick > 0):
			h.comment, h.qPick, h.result = false, 0, ""
		case h.peekOpen:
			// Claude Code: Esc closes the peek, a typed reply or not
			// (`enter to send · esc to close`); Ctrl+Y brings it back.
			h.stashReply()
			h.peekOpen, h.peek, h.result = false, nil, ""
			h.comment, h.qPick, h.armed = false, 0, -1
		case !h.in.Empty():
			// Claude Code: the first Esc on a typed task says `esc
			// again to clear`, the second clears it (`esc×2 to clear`).
			// Shell mode with nothing typed leaves at once.
			if !escClear && h.in.Value() != "" {
				h.escAt = env.Now
				return true, nil
			}
			h.in.Clear()
			h.unsay()
			h.sayFor(noteCleared, clearedText, clearedFor)
		case h.gone != "":
			// The session the view came from was removed: Esc leaves
			// sxh (Claude Code 2.1.341 prints how to resume it).
			return true, emit(LeaveIntent{Quit: true, Removed: h.gone})
		default:
			return true, emit(LeaveIntent{Quit: h.o.Root})
		}
		return true, nil
	}
	return false, nil
}

// modeAction handles the keys of the filter and of an in-place rename;
// done false lets the hub handle the action as usual.
func (h *Hub) modeAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case ActOpen, ActDispOpen:
		if h.mode == "rename" {
			return true, h.saveRename()
		}
		// Claude Code: Enter opens the selected match (`enter to open`).
		if r := h.selRow(); r == nil || r.kind == rowHeader {
			return true, nil
		}
		cmd := h.attach()
		h.endFind(false)
		return true, cmd
	case ActBack, keymap.AppEscape:
		if h.mode == "rename" {
			h.mode, h.renID = "", ""
			h.ren.Clear()
			return true, nil
		}
		h.endFind(true)
		return true, nil
	case ActFind:
		return true, nil // already finding
	case ActTop, ActBottom, ActAttach, ActOpenNth, ActFork:
		if key == "home" || key == "end" || key == "right" || strings.HasPrefix(key, "alt+") {
			h.edit(keyPress(key))
			return true, nil
		}
	case ActUp, ActDown, ActGroupUp, ActGroupDn:
		return h.mode == "rename", nil
	case keymap.ComposerNewline:
		return true, nil // one line
	}
	if h.mode == "rename" {
		return true, nil // the row's other keys wait until the title is saved
	}
	return false, nil
}

// answerConfirm runs or cancels the pending confirmation.
func (h *Hub) answerConfirm(yes bool) tea.Cmd {
	c := h.confirm
	h.confirm = nil
	if !yes {
		h.say("cancelled")
		if c.cancel != nil {
			c.cancel()
		}
		return nil
	}
	h.unsay()
	return c.run()
}

// Interrupt handles Ctrl+C in the hub (HUB-11): clear the input, then a
// double press leaves sxh.
func (h *Hub) Interrupt(env dialogs.Env) (bool, tea.Cmd) {
	h.now = env.Now
	if h.out != nil {
		return true, nil // the view's keys are RawKey's
	}
	switch {
	case h.confirm != nil:
		return true, h.answerConfirm(false)
	case h.mode == "rename":
		h.mode, h.renID = "", ""
		h.ren.Clear()
		return true, nil
	case h.mode == "find":
		h.endFind(true)
		return true, nil
	}
	if !h.ctrlC.IsZero() && env.Now.Sub(h.ctrlC) < exitArm {
		return true, emit(LeaveIntent{Quit: true, End: h.endOnExit(), Silent: true})
	}
	// Claude Code 2.1.337: the first Ctrl+C always arms the exit. It
	// also closes the peek (the typed reply stays the row's) or clears
	// a typed task, which then reads `Cleared · ctrl+y to restore` once
	// the exit notice left.
	cleared := false
	switch {
	case h.peekOpen:
		h.stashReply()
		h.peekOpen, h.peek, h.result = false, nil, ""
		h.comment, h.qPick, h.armed = false, 0, -1
	case !h.in.Empty():
		h.in.Clear()
		cleared = true
	}
	h.ctrlC = env.Now
	h.sayFor(noteExit, h.exitText(), exitArm)
	if cleared {
		h.notes.Add(statusline.Notice{Key: noteCleared, Text: clearedText, Priority: statusline.NoticeHigh, Timeout: clearedFor - exitArm}, h.now)
	}
	return true, nil
}

// exitText is Claude Code's line after the first Ctrl+C: `Press Ctrl-C
// again to exit`, and how many agents keep running (the rows awaiting
// input and working) when some do.
func (h *Hub) exitText() string {
	text := "Press Ctrl-C again to exit"
	need, working, _ := h.Counts()
	if n := need + working; n > 0 {
		text += " · " + plural(n, "agent") + " will keep running"
	}
	return text
}

// Claude Code's hint after a typed task was cleared (Esc twice, Ctrl+C):
// it lasts 5 s, and Ctrl+Y brings the text back.
const (
	noteCleared = "cleared"
	clearedText = "Cleared · ctrl+y to restore"
	clearedFor  = 5 * time.Second
)

// HandleKey handles text input and the peek decision keys.
func (h *Hub) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	h.now = env.Now
	if h.out != nil {
		return true, nil
	}
	h.escAt = time.Time{}
	k := msg.Keystroke()
	if h.pick != nil {
		h.pickerKey(k)
		return true, nil
	}
	if h.confirm != nil {
		if c := h.confirm; (k == "n" || k == "N") && c.no != nil {
			h.confirm = nil
			h.unsay()
			return true, c.no()
		}
		return true, h.answerConfirm(k == "y" || k == "Y")
	}
	if h.helpOpen {
		h.helpOpen = false
		return true, nil
	}
	h.shortcuts = false
	if h.mode == "form" {
		return true, h.formAction("", k, &msg)
	}
	inPeek := h.peekOpen && h.peek != nil && h.mode == ""
	if inPeek && h.rep.Empty() && len(h.peek.Approvals) > 0 {
		if cmd, ok := h.decideKey(env, k); ok {
			return true, cmd
		}
	}
	if inPeek && h.rep.Empty() && len(h.peek.Questions) > 0 {
		if cmd, ok := h.answerKey(k); ok {
			return true, cmd
		}
	}
	if k == "left" && !h.typing() {
		return true, nil
	}
	if !h.peekOpen && h.mode == "" {
		h.unsay()
	}
	h.edit(msg)
	h.syncFind()
	return true, nil // modal: the input takes every other key
}

// Paste adds pasted text to the focused input: multi-line text keeps its
// lines, and a long paste collapses to a placeholder as in the
// conversation (the full text is sent).
func (h *Hub) Paste(text string) bool {
	if h.out != nil {
		h.outputPaste(text)
		return true
	}
	if h.mode != "" {
		text = strings.Join(strings.Fields(text), " ") // one line
	}
	h.note(h.input().HandlePaste(text))
	h.input().CloseMenu()
	h.syncFind()
	return true
}

func (h *Hub) typeText(t string) {
	t = term.Sanitize(t, term.Inline)
	if t == "!" && h.input() == h.in && h.in.Empty() && !h.in.ShellMode() {
		h.edit(keyPress("!")) // "!" on an empty draft: shell mode
		return
	}
	h.input().InsertText(t)
	h.closeMenus()
	h.syncFind()
	if !h.peekOpen && h.mode == "" {
		h.unsay()
	}
}

// take sends the focused input's draft: "\" then Enter inserts a newline
// instead (ok false), as in the conversation. The input is cleared.
func take(c *composer.Model) (string, bool) {
	r := c.Do(composer.ActionSubmit)
	c.CloseMenu()
	if r.Submit == nil {
		return "", false
	}
	return r.Submit.Text, true
}

// backslashEnter reports whether Enter would turn a "\" before the caret
// into a newline.
func backslashEnter(c *composer.Model) bool {
	v, i := []rune(c.Value()), c.Cursor()
	return i > 0 && i <= len(v) && v[i-1] == '\\' && (i == len(v) || v[i] == '\n')
}

func (h *Hub) dispatch(attach bool) tea.Cmd {
	if backslashEnter(h.in) {
		take(h.in)
		return nil
	}
	if _, ok := h.in.MentionQuery(); ok && h.in.MenuOpen() {
		h.syncMentions()
		h.note(h.in.Do(composer.ActionSubmit)) // Enter picks the "@" row
		h.syncMentions()
		return nil
	}
	shell := h.in.ShellMode()
	text := strings.TrimSpace(h.in.Expanded())
	if !shell && strings.HasPrefix(text, "/") {
		if done, run := h.slashEnter(text); done {
			if run == nil {
				return nil
			}
			typed := "/" + run.name
			if a := strings.TrimSpace(run.args); a != "" {
				typed += " " + a
			}
			h.in.Clear()
			return h.hubCommand(run.name, run.args, typed)
		}
	}
	if len([]rune(text)) < minTask && !(shell && text != "") {
		// Claude Code: a hint, and the text stays.
		h.say(tooShort)
		return nil
	}
	if !h.o.CanSubmit {
		h.say("dispatching needs a controller role")
		return nil
	}
	if t, ok := take(h.in); ok {
		text = strings.TrimSpace(t)
	}
	in := DispatchIntent{Text: text, Attach: attach || h.def.Foreground, Shell: shell, Model: h.def.Model, Effort: h.def.Effort, Mode: h.dispatchMode(), Fast: h.def.Fast, Name: h.def.Title}
	if !shell && strings.HasPrefix(text, "/") {
		name, args, _ := strings.Cut(strings.TrimPrefix(text, "/"), " ")
		if c, ok := h.menuCommand(name); ok && c.Dispatch {
			in.Command, in.Args = c.Name, strings.TrimSpace(args)
		}
	}
	h.def.Title = "" // the title is the next session's only
	in.Workspace, in.Text = h.dispatchWorkspace(in.Text)
	if in.Workspace == "" {
		in.Workspace = h.def.Workspace
	}
	if !shell && in.Command == "" {
		in.Agent, in.Text = h.dispatchAgent(in.Text)
	}
	if !shell && len([]rune(in.Text)) < minTask {
		h.restore(text)
		h.say(tooShort)
		return nil
	}
	// A shell job runs in the hub's workspace (Claude Code): only a
	// model session is isolated.
	switch iso := h.isolate(); {
	case shell:
	case iso == "worktree":
		in.Worktree = true
	case iso == "ask":
		yes, no := in, in
		yes.Worktree = true
		h.confirm = &confirmation{
			text:   "Start it in a new git worktree? y worktree " + "· n shared workspace · esc to cancel",
			run:    func() tea.Cmd { h.progress("dispatching…"); return emit(yes) },
			no:     func() tea.Cmd { h.progress("dispatching…"); return emit(no) },
			cancel: func() { h.restore(text) },
		}
		return nil
	}
	h.progress("dispatching…")
	return emit(in)
}

// restore puts a taken draft back into the empty dispatch input.
func (h *Hub) restore(text string) {
	if h.in.Empty() {
		h.in.SetValue(text)
	}
}

// dispatchWorkspace takes the first "@<workspace>" token naming a known
// workspace out of the task: the session starts there.
func (h *Hub) dispatchWorkspace(text string) (string, string) {
	known := map[string]bool{}
	for _, ws := range h.workspaces() {
		known[ws] = true
	}
	words := strings.Split(text, " ")
	for i, w := range words {
		if !strings.HasPrefix(w, "@") || len(w) < 2 {
			continue
		}
		p := filepath.Clean(strings.TrimPrefix(w, "@"))
		if known[p] {
			rest := strings.TrimSpace(strings.Join(append(append([]string{}, words[:i]...), words[i+1:]...), " "))
			return p, rest
		}
	}
	return "", text
}

// dispatchAgent takes the agent a task starts with: "@rev task" or
// "@agent-rev task" gives ("rev", "task") when rev is an agent of the
// "@" menu; ("", text) otherwise.
func (h *Hub) dispatchAgent(text string) (string, string) {
	first, rest, _ := strings.Cut(text, " ")
	if !strings.HasPrefix(first, "@") || strings.TrimSpace(rest) == "" {
		return "", text
	}
	name := strings.TrimPrefix(first, "@")
	for _, a := range h.agents {
		known := a.Label
		if known == "" {
			known = strings.TrimPrefix(a.Value, "agent-")
		}
		if known != "" && (name == known || name == "agent-"+known) {
			return known, strings.TrimSpace(rest)
		}
	}
	return "", text
}

// hubCommand runs a dispatch-input slash command (HUB-10).
func (h *Hub) hubCommand(name, args, typed string) tea.Cmd {
	arg := strings.TrimSpace(args)
	switch name {
	// /model and /effort set what new sessions from this view start
	// with, in Claude Code 2.1.341's words (live, hub-header.txt).
	case "model":
		switch strings.ToLower(arg) {
		case "":
			if len(h.o.Models) == 0 {
				h.say("new sessions use " + h.newSessionModel() + " · /model <name> changes it")
				return nil
			}
			h.openPicker("model")
			return nil
		case "default":
			h.def.Model = ""
			h.say("Model for new sessions reset to " + h.newSessionModel())
			return nil
		}
		if h.o.ModelName != nil {
			if _, ok := h.o.ModelName(arg); !ok {
				h.restore(typed)
				// Claude Code's two spaces after /model.
				h.say("Unknown model '" + arg + "'. Type /model  to see options")
				return nil
			}
		}
		h.def.Model = arg
		h.say("Model set to " + arg + " for new sessions from this window (not saved)")
		return nil
	case "effort":
		switch l := strings.ToLower(arg); l {
		case "":
			h.openPicker("effort")
		case "low", "medium", "high", "xhigh", "max":
			h.def.Effort = l
			h.say("Effort set to " + l + " for new sessions from this window (not saved)")
		case "auto", "default":
			h.def.Effort = ""
			h.say("Effort for new sessions reset to " + nonEmpty(h.newSessionEffort(), "the default"))
		default:
			h.restore(typed)
			h.say("Unknown effort '" + arg + "'. Use low, medium, high, xhigh, max, or default")
		}
		return nil
	case "fast":
		if !h.o.CanFast {
			h.restore(typed)
			h.say(h.unavailableCommand(name))
			return nil
		}
		switch l := strings.ToLower(arg); l {
		case "":
			h.openPicker("fast")
		case "on", "off":
			h.def.Fast = l
			h.say("Fast mode " + l + " for new sessions from this window (not saved)")
		case "default":
			h.def.Fast = ""
			h.say("Fast mode for new sessions reset to " + nonEmpty(h.o.Fast, "off"))
		default:
			h.restore(typed)
			h.say("Unknown /fast option '" + arg + "'. Use on, off, or default")
		}
		return nil
	case "mode":
		switch arg {
		case "acceptEdits", "plan", "bypassPermissions", "dontAsk":
			h.def.Mode = arg
		case "default":
			h.def.Mode = ""
		default:
			h.restore(typed)
			h.say("/mode default | acceptEdits | plan | bypassPermissions | dontAsk")
			return nil
		}
	case "isolate":
		switch strings.ToLower(arg) {
		case "worktree", "ask":
			if !h.o.CanWorktree {
				h.say("worktree sessions need daemon support (session.create_worktree)")
				return nil
			}
			h.def.Isolate = strings.ToLower(arg)
		case "shared":
			h.def.Isolate = "shared"
		default:
			h.restore(typed)
			h.say("/isolate worktree | shared | ask")
			return nil
		}
	case "new":
		h.openForm()
		return nil
	case "resume":
		// Claude Code: /resume in the dispatch input opens a picker of
		// past sessions (removed rows included).
		return emit(SessionsIntent{})
	case "exit":
		// Claude Code 2.1.341: /exit in the agents view leaves at once
		// and prints nothing; the sessions keep running.
		return emit(LeaveIntent{Quit: true, End: h.endOnExit(), Silent: true})
	default:
		h.restore(typed)
		// The hint row takes the menu's place (for /stop, which the
		// menu does not list, it would read `No commands match`).
		h.in.CloseMenu()
		h.say(h.unavailableCommand(name))
		return nil
	}
	h.say("next sessions: " + h.defaultsText(" "+"·"+" ") + " · the open session is unchanged")
	return nil
}

// isolate is where the next session starts: "worktree" (the default, as
// in Claude Code 2.1.341: the session moves into its own git worktree
// before its first edit), "shared" or "ask"; "shared" when the daemon
// cannot isolate sessions.
func (h *Hub) isolate() string {
	if !h.o.CanWorktree {
		return "shared"
	}
	return nonEmpty(h.def.Isolate, "worktree")
}

// defaultsText is the defaults line's content (after "new: ").
func (h *Hub) defaultsText(sep string, wsW ...int) string {
	parts := []string{nonEmpty(h.def.Model, nonEmpty(h.o.Model, "default model"))}
	if e := nonEmpty(h.def.Effort, h.o.Effort); e != "" {
		parts = append(parts, "effort "+e)
	} else {
		parts = append(parts, "default effort")
	}
	if md := nonEmpty(h.def.Mode, h.o.Mode); md != "" && md != "default" {
		parts = append(parts, md)
	}
	ws := nonEmpty(h.def.Workspace, nonEmpty(h.o.Workspace, "."))
	if len(wsW) > 0 {
		ws = term.ElidePath(ws, wsW[0])
	}
	parts = append(parts, ws)
	switch h.isolate() {
	case "worktree":
		parts = append(parts, "new worktree")
	case "ask":
		parts = append(parts, "worktree: ask")
	default:
		parts = append(parts, "shared workspace")
	}
	return strings.Join(parts, sep)
}

// attach opens the selected row: a session attaches, a child opens in
// its root's child view, a header collapses or expands its group.
func (h *Hub) attach() tea.Cmd {
	r := h.selRow()
	if r == nil {
		return nil
	}
	h.follow()
	switch r.kind {
	case rowHeader:
		h.disarm()
		h.toggleCollapse(r.sec)
		return h.savePrefs()
	case rowChild:
		return emit(AttachChildIntent{RootID: r.root, ChildID: r.e.SessionID})
	}
	h.markSeen(r.e.SessionID)
	if h.jobRow(r.e) {
		// Claude Code: Enter on a `!` job opens its output (a job just
		// dispatched, not listed yet: the session's latest job).
		id := ""
		if r.e.Shell != nil {
			id = r.e.Shell.ShellID
		}
		return tea.Batch(h.savePrefs(), emit(OpenJobIntent{SessionID: r.e.SessionID, ShellID: id}))
	}
	return tea.Batch(h.savePrefs(), emit(AttachIntent{SessionID: r.e.SessionID}))
}

// jobRow reports the row of a shell job session on a daemon that serves
// its terminal: Enter opens its output, a reply is its input, the peek
// is its line (Claude Code's `!` jobs, HUB-30).
func (h *Hub) jobRow(e *Entry) bool { return h.o.Terminal && e != nil && e.ShellJob }

// entryOf finds a listed session or an expanded child by id.
func (h *Hub) entryOf(id string) *Entry {
	if e := h.entries[id]; e != nil {
		return e
	}
	for _, rows := range h.trees {
		for _, c := range rows {
			if c.e.SessionID == id {
				return c.e
			}
		}
	}
	return nil
}

// peekable is the session the selected row peeks at ("" on a header).
func (h *Hub) peekable() string {
	r := h.selRow()
	if r == nil || r.kind == rowHeader {
		return ""
	}
	return r.e.SessionID
}

func (h *Hub) togglePeek() tea.Cmd {
	if h.peekOpen {
		h.stashReply() // kept for the row; Ctrl+Y brings it back too
		h.peekOpen, h.peek, h.result = false, nil, ""
		return nil
	}
	id := h.peekable()
	if id == "" {
		return nil
	}
	h.follow()
	h.peekOpen, h.peekID, h.peek, h.result = true, id, nil, ""
	// Claude Code: the peek's key hints stand in the footer's row; a
	// notice that was there shows again when the peek closes.
	h.peekHid = statusline.Notice{}
	if n, ok := h.notes.At(h.now); ok && n.Key != noteProgress {
		h.peekHid = n
	}
	h.loadReply(id)
	h.markSeen(id)
	return tea.Batch(h.savePrefs(), emit(PeekIntent{SessionID: id}))
}

// peekFollow moves the peek with the selection (↑/↓ peek adjacent rows;
// a header keeps the last peek).
func (h *Hub) peekFollow() tea.Cmd {
	id := h.peekable()
	if !h.peekOpen || id == h.peekID || id == "" {
		return nil
	}
	h.stashReply()
	h.peekID, h.peek, h.result = id, nil, ""
	h.loadReply(id)
	h.markSeen(id)
	return tea.Batch(h.savePrefs(), emit(PeekIntent{SessionID: id}))
}

// stashReply keeps the unsent reply for its row and empties the field
// (Claude Code keeps a reply draft per row; the field's kill ring has it
// too, for Ctrl+Y). A comment for an approval is not a reply.
func (h *Hub) stashReply() {
	if !h.peekOpen || h.peekID == "" {
		return
	}
	if v := h.rep.Value(); v != "" && !h.comment {
		h.drafts[h.peekID] = v
	} else {
		delete(h.drafts, h.peekID)
	}
	h.rep.Clear()
}

// loadReply puts a row's kept reply back into the field.
func (h *Hub) loadReply(id string) {
	if v := h.drafts[id]; v != "" && h.rep.Empty() {
		h.rep.SetValue(v)
	}
}

// savePrefs asks the app to store the prefs when they changed.
func (h *Hub) savePrefs() tea.Cmd {
	if !h.prefsDirty {
		return nil
	}
	h.prefsDirty = false
	if !h.loading && !h.fallbk {
		for id := range h.prefs.Seen {
			if h.entries[id] == nil {
				delete(h.prefs.Seen, id) // archived or deleted
			}
		}
	}
	return emit(PrefsIntent{Prefs: h.prefs.clone()})
}

// uncollapse unfolds a section.
func (h *Hub) uncollapse(sec string) {
	if h.collapsed(sec) {
		h.toggleCollapse(sec)
	}
}

func (h *Hub) toggleCollapse(sec string) {
	h.prefsDirty = true
	for i, c := range h.prefs.Collapsed {
		if c == sec {
			h.prefs.Collapsed = append(h.prefs.Collapsed[:i:i], h.prefs.Collapsed[i+1:]...)
			return
		}
	}
	h.prefs.Collapsed = append(h.prefs.Collapsed, sec)
}

// toggleChildren shows or hides the subagents of the selected row (Tab,
// HUB-13); the tree is read when shown.
func (h *Hub) toggleChildren() tea.Cmd {
	r := h.selRow()
	if r == nil || r.kind == rowHeader {
		return nil
	}
	id := r.e.SessionID
	if r.kind == rowChild {
		id = r.root
	}
	if h.expanded[id] {
		delete(h.expanded, id)
		h.selectKey(id)
		return nil
	}
	if e := h.entries[id]; e == nil || e.Children == 0 {
		h.say("this session has no subagents")
		return nil
	}
	h.expanded[id] = true
	return emit(TreeIntent{SessionID: id})
}

// togglePin pins or unpins the selected session (Alt+p): pinned rows
// are listed first, in the Pinned group, in the order pinned.
func (h *Hub) togglePin() tea.Cmd {
	e := h.selEntry()
	if e == nil {
		return nil
	}
	h.follow() // the selection goes with the row into or out of Pinned
	h.disarm()
	h.prefsDirty = true
	for i, p := range h.prefs.Pinned {
		if p == e.SessionID {
			h.prefs.Pinned = append(h.prefs.Pinned[:i:i], h.prefs.Pinned[i+1:]...)
			return h.savePrefs() // no notice, as Claude Code: the row moves
		}
	}
	h.prefs.Pinned = append(h.prefs.Pinned, e.SessionID)
	h.uncollapse(pinnedSec) // Claude Code unfolds Pinned for the new pin
	return h.savePrefs()
}

// reorder moves the selected session up or down inside its group
// (Shift+↑/↓); the manual order is kept with the prefs.
func (h *Hub) reorder(d int) tea.Cmd {
	r := h.selRow()
	if r == nil || r.kind != rowSession {
		return nil
	}
	var ids []string
	for _, s := range h.sections() {
		if s.key != r.sec {
			continue
		}
		for _, e := range s.rows {
			ids = append(ids, e.SessionID)
		}
	}
	i := -1
	for j, id := range ids {
		if id == r.e.SessionID {
			i = j
		}
	}
	j := i + d
	if i < 0 || j < 0 || j >= len(ids) {
		return nil
	}
	h.follow()
	ids[i], ids[j] = ids[j], ids[i]
	if r.sec == pinnedSec {
		h.prefs.Pinned = ids
	} else {
		if h.prefs.Order == nil {
			h.prefs.Order = map[string][]string{}
		}
		h.prefs.Order[r.sec] = ids
	}
	h.prefsDirty = true
	return h.savePrefs()
}

// pendingName is a name saved in the hub (h.renamed): until is zero while
// session.update runs, then the time the confirmation may take.
type pendingName struct {
	name  string
	until time.Time
}

// renameConfirm is how long a saved name waits for an overview that
// carries it before the overview's name is believed again.
const renameConfirm = 10 * time.Second

// startRename edits the selected session's name in place (Ctrl+R, as
// Claude Code's agents:rename): the name cell becomes a field, caret at
// the end. Claude Code 2.1.336 prefills it with the session's own name
// (state.name, white space collapsed) and leaves it empty for a session
// that has none and is labelled from its prompt; in sxh that is a name
// given at creation (the hub names a dispatch after its prompt), so the
// field starts empty unless a rename set the name (name_source "user").
// A group header or a session still starting has no name to edit: the
// key does nothing there.
func (h *Hub) startRename() tea.Cmd {
	r := h.selRow()
	if r == nil || r.kind == rowHeader {
		return nil
	}
	e := h.selEntry()
	if e == nil || e.Status == StatusStarting {
		return nil
	}
	if !h.o.CanSubmit {
		h.say("renaming needs a controller role")
		return nil
	}
	h.follow()
	h.mode, h.renID = "rename", e.SessionID
	h.ren.SetValue(h.renamePrefill(e))
	return nil
}

// renamePrefill is the text the rename field starts with: the session's
// name when the user chose it, else "" (see startRename).
func (h *Hub) renamePrefill(e *Entry) string {
	if h.o.NameSource && !named(e) {
		if _, ok := h.renamed[e.SessionID]; !ok {
			return ""
		}
	}
	return strings.Join(strings.Fields(e.Name), " ")
}

// saveRename saves the edited name (Enter): trimmed; an empty or
// unchanged name changes nothing. The row shows the new name at once,
// with no notice (Claude Code); a failure puts the old name back and
// says so.
func (h *Hub) saveRename() tea.Cmd {
	name := strings.TrimSpace(strings.Join(strings.Fields(h.ren.Value()), " "))
	id := h.renID
	h.mode, h.renID = "", ""
	h.ren.Clear()
	e := h.entries[id]
	// Claude Code saves any non-empty name; an unchanged one the user
	// already chose changes nothing, a derived one typed again becomes
	// the user's.
	if e == nil || name == "" || (name == e.Name && (e.NameSource == "user" || !h.o.NameSource)) {
		return nil
	}
	return h.rename(e, name)
}

// rename shows name on e's row at once and emits the session.update.
func (h *Hub) rename(e *Entry, name string) tea.Cmd {
	in := RenameIntent{SessionID: e.SessionID, Name: name, Old: e.Name, OldSource: e.NameSource}
	e.Name, e.NameSource = name, "user"
	if h.renamed == nil {
		h.renamed = map[string]pendingName{}
	}
	h.renamed[e.SessionID] = pendingName{name: name}
	return emit(in)
}

// RenameDone reports the result of a rename (session.update): on success
// the name stays until an overview confirms it; on failure the old name
// comes back with Claude Code's notice.
func (h *Hub) RenameDone(r RenameIntent, err error, now time.Time) {
	h.now = now
	p, ok := h.renamed[r.SessionID]
	if !ok || p.name != r.Name {
		if err != nil {
			h.result_("Couldn't rename: " + err.Error())
		}
		return // a later rename of the same row is in flight
	}
	if err == nil {
		h.renamed[r.SessionID] = pendingName{name: r.Name, until: now.Add(renameConfirm)}
		return
	}
	delete(h.renamed, r.SessionID)
	if e := h.entries[r.SessionID]; e != nil && e.Name == r.Name {
		e.Name, e.NameSource = r.Old, r.OldSource
	}
	h.result_("Couldn't rename: " + err.Error() + " · the session may have been removed")
}

// endFind leaves the filter (Esc, Ctrl+C or an opened match): every row
// is listed again and, with restore, the row selected before Ctrl+F is
// selected again (Claude Code's savedFocusJobId).
func (h *Hub) endFind(restore bool) {
	h.mode, h.filter = "", ""
	h.find.Clear()
	if restore && h.findPrev != "" && rowAt(h.listRows(), h.findPrev) != nil {
		h.selectKey(h.findPrev)
	}
	h.findPrev = ""
}

// findPrefixed reports a text that is a filter: it starts with one of
// Claude Code's prefixes, `a:`, `n:` (name, what Ctrl+F writes) or `s:`
// (state). Claude Code 2.1.358 (live): the agents view has one input,
// and it is the filter (`⌕ n:…`) exactly while its text starts so.
func findPrefixed(v string) bool {
	return len(v) >= 2 && v[1] == ':' && (v[0] == 'a' || v[0] == 'n' || v[0] == 's')
}

// syncFind follows the text after an edit, as Claude Code does: a task
// that now starts with a filter prefix is the filter (typing `s:` on an
// empty input finds by state), and a filter whose prefix was edited away
// is a task again (Backspace on `⌕ n:` leaves the filter).
func (h *Hub) syncFind() {
	switch {
	case h.mode == "find":
		v := h.find.Value()
		if findPrefixed(v) {
			h.setFilter(v)
			return
		}
		h.endFind(true)
		h.in.SetValue(v)
	case h.mode == "" && !h.peekOpen && !h.in.ShellMode():
		v := h.in.Value()
		if !findPrefixed(v) || strings.Contains(v, "\n") {
			return
		}
		h.findPrev = h.Selected()
		h.mode = "find"
		h.unsay()
		h.in.Clear()
		h.find.SetValue(v)
		h.setFilter(v)
		h.selectKey("")
	}
}

// setFilter applies the find query; the selection stays on a listed row.
func (h *Hub) setFilter(q string) {
	h.filter = strings.TrimSpace(q)
	if rowAt(h.listRows(), h.sel) == nil {
		h.selectKey("")
	}
}

func (h *Hub) sendReply(withApprove bool) tea.Cmd {
	e := h.entryOf(h.peekID)
	if backslashEnter(h.rep) {
		take(h.rep)
		return nil
	}
	text := strings.TrimSpace(h.rep.Expanded())
	if e == nil || text == "" {
		return nil
	}
	if h.jobRow(e) && !h.comment {
		// Claude Code: a reply to a `!` job is its input; an ended job
		// refuses it and the text stays.
		if e.Shell == nil && e.Status == StatusStarting {
			// Just dispatched, not listed yet: the reply goes to the
			// session's running job.
			if !h.o.CanSubmit {
				h.result = "replying needs a controller role"
				return nil
			}
			if t, ok := take(h.rep); ok {
				text = strings.TrimSpace(t)
			}
			delete(h.drafts, e.SessionID)
			delete(h.refused, e.SessionID)
			return emit(ReplyIntent{SessionID: e.SessionID, Text: text, Mode: "job"})
		}
		if !shellRunning(e) {
			// sxh-daemon knows whether the output is still kept; the
			// text stays in the reply either way.
			if e.Shell == nil || e.Shell.State == ShellStopped {
				h.refused[e.SessionID] = outputGoneText
				return nil
			}
			return emit(ReplyIntent{SessionID: e.SessionID, ShellID: e.Shell.ShellID, Text: text, Mode: "job"})
		}
		if !h.o.CanSubmit {
			h.result = "replying needs a controller role"
			return nil
		}
		if t, ok := take(h.rep); ok {
			text = strings.TrimSpace(t)
		}
		delete(h.drafts, e.SessionID)
		delete(h.refused, e.SessionID)
		// The row reads the reply until the job prints again.
		e.Activity, e.Shell.LastLine, e.shellSeen = text, text, h.now
		if e.Shell.Waiting && e.Status == StatusNeedsInput {
			// A job that waited at a prompt works again at once
			// (Claude Code: its output, the echo, ends the wait).
			e.Shell.Waiting, e.Status = false, StatusRunning
		}
		return emit(ReplyIntent{SessionID: e.SessionID, ShellID: e.Shell.ShellID, Text: text, Mode: "job"})
	}
	if strings.HasPrefix(text, "/") {
		return h.replyCommand(e, text)
	}
	if cmd, ok := strings.CutPrefix(text, "!"); ok && !h.comment {
		// MSG-18: `!` runs a command in the session (session.shell).
		cmd = strings.TrimSpace(cmd)
		switch {
		case !h.o.CanShell:
			h.result = "! commands need daemon support (user_shell)"
			return nil
		case !h.o.CanSubmit:
			h.result = "running a command needs a controller role"
			return nil
		case cmd == "":
			return nil
		}
		take(h.rep)
		h.result = "running ! " + cmd + "…"
		return emit(ReplyIntent{SessionID: e.SessionID, Text: cmd, Mode: "shell"})
	}
	if h.comment && h.peek != nil && len(h.peek.Approvals) > 0 {
		// c: the comment goes with the decision (Enter rejects with it,
		// Ctrl+Enter approves with it); the high-risk rule still applies.
		if withApprove {
			if cmd, ok := h.decide(0, text); ok {
				take(h.rep)
				return cmd
			}
			return nil
		}
		cmd, _ := h.decide(len(h.peekOptions())-1, text)
		take(h.rep)
		return cmd
	}
	if !h.o.CanSubmit {
		h.result = "replying needs a controller role"
		return nil
	}
	mode := "submit"
	switch groupOf(e) {
	case GroupRunning:
		if turnRuns(e) {
			mode = "steer"
		}
	case GroupNeedsYou:
		if h.peek != nil && len(h.peek.Approvals) > 0 || e.PendingApprovals > 0 || e.ChildrenNeedingInput > 0 {
			h.result = "a reply never decides an approval: a, s or r decide; c adds a comment"
			return nil
		}
		if e.PendingInteractions > 0 {
			q := h.firstQuestion()
			if q == nil {
				h.result = "answer the question in the session: → to attach"
				return nil
			}
			take(h.rep)
			h.result = "sending the answer…"
			return emit(QuestionIntent{SessionID: q.SessionID, InteractionID: q.ID, Answers: map[string]any{q.Questions()[0].Question: map[string]string{"other": text}}})
		}
	}
	if t, ok := take(h.rep); ok {
		text = strings.TrimSpace(t)
	}
	h.result = "sending…"
	return emit(ReplyIntent{SessionID: e.SessionID, TurnID: e.TurnID, Text: text, Mode: mode})
}

// firstQuestion is the peek's first question when it can be answered
// here: one single-choice question (several questions or multi-select
// answers need the full question pane, → to attach).
func (h *Hub) firstQuestion() *state.Interaction {
	if h.peek == nil || len(h.peek.Questions) == 0 {
		return nil
	}
	q := &h.peek.Questions[0]
	qs := q.Questions()
	if len(qs) != 1 || qs[0].MultiSelect {
		return nil
	}
	return q
}

// answerKey picks a question option by its number (then Enter answers,
// as in Claude Code).
func (h *Hub) answerKey(k string) (tea.Cmd, bool) {
	if len(k) != 1 || k[0] < '1' || k[0] > '9' {
		return nil, false
	}
	q := h.firstQuestion()
	if q == nil {
		h.result = "this question needs the full question pane: → to attach"
		return nil, true
	}
	if !h.o.CanSubmit {
		h.result = "answering needs a controller role"
		return nil, true
	}
	n := int(k[0] - '0')
	opts := q.Questions()[0].Options
	if n > len(opts) {
		h.result = "no option " + k
		return nil, true
	}
	h.qPick = n
	h.result = "enter to answer: " + term.Sanitize(opts[n-1].Label, term.Inline)
	return nil, true
}

// answerPicked sends the picked option.
func (h *Hub) answerPicked() tea.Cmd {
	q := h.firstQuestion()
	if q == nil || h.qPick < 1 {
		return nil
	}
	qq := q.Questions()[0]
	if h.qPick > len(qq.Options) {
		return nil
	}
	label := qq.Options[h.qPick-1].Label
	h.qPick = 0
	h.result = "sending the answer…"
	return emit(QuestionIntent{SessionID: q.SessionID, InteractionID: q.ID, Answers: map[string]any{qq.Question: label}})
}

// replyCommand runs a hub command typed in the peek reply (HUB-08).
func (h *Hub) replyCommand(e *Entry, text string) tea.Cmd {
	name, arg, _ := strings.Cut(strings.TrimPrefix(text, "/"), " ")
	take(h.rep)
	switch strings.ToLower(name) {
	case "rename":
		// Claude Code runs /rename from the peek at once, even while the
		// session works.
		newName := strings.TrimSpace(strings.Join(strings.Fields(arg), " "))
		if newName == "" {
			h.result = "/rename <name> · or ctrl+r on the row"
			return nil
		}
		if newName == e.Name && (e.NameSource == "user" || !h.o.NameSource) {
			return nil
		}
		return h.rename(e, newName)
	case "interrupt", "stop":
		if e.TurnID == "" {
			h.result = "no turn is running"
			return nil
		}
		return emit(StopIntent{SessionID: e.SessionID, TurnID: e.TurnID})
	case "archive":
		// /archive keeps the history (reversible, /resume finds it);
		// Ctrl+X twice deletes.
		return emit(ArchiveIntent{SessionID: e.SessionID})
	case "fork":
		return emit(ForkIntent{SessionID: e.SessionID})
	}
	if h.o.CanCommand && h.o.CanSubmit {
		// Any other command is the session's, as in Claude Code 2.1.358
		// (live): the reply is typed into the session. sxh's commands
		// run in a client, so it waits for the session to be opened and
		// the row reads it meanwhile.
		delete(h.drafts, e.SessionID)
		e.Activity = text
		return emit(ReplyIntent{SessionID: e.SessionID, Text: text, Mode: "command"})
	}
	h.result = "unknown hub command /" + name + " (use /interrupt, /rename, /archive or /fork)"
	return nil
}

// peekOption is one decision offered for the first pending approval:
// approve, the grant options the daemon offers, reject.
type peekOption struct {
	label   string
	approve bool
	scope   string
}

// peekOptions are the first approval's options, as the approval prompt
// offers them (never client-invented scopes).
func (h *Hub) peekOptions() []peekOption {
	if h.peek == nil || len(h.peek.Approvals) == 0 {
		return nil
	}
	a := h.peek.Approvals[0]
	opts := []peekOption{{label: "approve", approve: true}}
	if h.grants {
		if len(a.GrantOptions) > 0 {
			for _, g := range a.GrantOptions {
				if g.Scope == "" || g.Scope == "once" {
					continue
				}
				label := term.Sanitize(g.Label, term.Inline)
				if label == "" {
					label = "approve, don't ask again (" + g.Scope + ")"
				}
				opts = append(opts, peekOption{label: label, approve: true, scope: g.Scope})
			}
		} else {
			for _, sc := range a.Scopes {
				if sc == "" || sc == "once" {
					continue
				}
				label := "approve for this " + sc
				if sc == "session" {
					label = "approve for this session"
				}
				opts = append(opts, peekOption{label: label, approve: true, scope: sc})
			}
		}
	}
	return append(opts, peekOption{label: "reject"})
}

// decideKey maps a / s / r / c and option digits to a decision on the
// first pending approval (HUB-09). Decisions need the whole subject
// visible; a high-risk approval needs a second press.
func (h *Hub) decideKey(env dialogs.Env, k string) (tea.Cmd, bool) {
	h.grants = env.HasGate("permission_grants")
	opts := h.peekOptions()
	idx := -1
	switch {
	case k == "a":
		idx = 0
	case k == "r":
		idx = len(opts) - 1
	case k == "s":
		for i, o := range opts {
			if o.scope == "session" {
				idx = i
			}
		}
		if idx < 0 {
			h.result = "approve for the session is not offered for this request"
			return nil, true
		}
	case k == "c":
		if !h.o.CanApprove {
			h.result = "deciding needs the approver role"
			return nil, true
		}
		h.comment = true
		h.result = "type a comment: enter rejects with it, ctrl+enter approves with it"
		return nil, true
	case len(k) == 1 && k[0] >= '1' && k[0] <= '9':
		idx = int(k[0] - '1')
		if idx >= len(opts) {
			h.result = "no option " + k
			return nil, true
		}
	default:
		return nil, false
	}
	return h.decide(idx, "")
}

// decide sends option idx of the first approval with an optional comment.
func (h *Hub) decide(idx int, note string) (tea.Cmd, bool) {
	ap := h.peek.Approvals[0]
	opts := h.peekOptions()
	if idx < 0 || idx >= len(opts) {
		return nil, true
	}
	if !h.o.CanApprove {
		h.result = "deciding needs the approver role"
		return nil, true
	}
	if !subjectFits(ap) {
		h.result = "the request is too long to decide here: → to attach and inspect"
		return nil, true
	}
	o := opts[idx]
	if o.approve && ap.Risk == state.RiskHigh && h.armed != idx {
		// PERM-15: a high-risk approval needs a second press.
		h.armed = idx
		h.result = "high-risk request · press the same key again to " + o.label
		return nil, true
	}
	h.armed, h.comment = -1, false
	d := DecideIntent{SessionID: ap.SessionID, ApprovalID: ap.ID, Approve: o.approve, Scope: o.scope, Note: note}
	if !o.approve && note == "" {
		d.Note = "rejected from the agent hub"
	}
	h.result = "sending decision…"
	return emit(d), true
}

// subjectFits reports whether the peek shows the whole request subject.
func subjectFits(a state.Approval) bool {
	subj := approvalSubject(a)
	return strings.Count(subj, "\n") < 8 && len(subj) < 600
}

func (h *Hub) stop(now time.Time) tea.Cmd {
	r := h.selRow()
	if r != nil && r.kind == rowHeader {
		if h.selLoose {
			// The header was reached because the selected row left
			// (Ctrl+X twice on the last row of the group above): Claude
			// Code's Ctrl+X does nothing there until the user selects
			// the header, so repeated presses never remove a group.
			return nil
		}
		return h.removeGroup(r, now)
	}
	if r != nil && r.kind == rowChild {
		h.say("stop a subagent from its root's agent panel: enter opens it")
		return nil
	}
	e := h.selEntry()
	if e == nil {
		return nil
	}
	if h.stopID == e.SessionID && h.stopSec == "" && now.Sub(h.stopAt) < stopArm {
		h.disarm()
		h.unsay()
		return emit(DeleteIntent{SessionID: e.SessionID})
	}
	// Claude Code's Ctrl+X stops a job under Needs input or Working
	// (also one at work without a turn: status working).
	running := e.TurnID != "" && (e.Status == StatusRunning || e.Status == StatusNeedsInput || e.Status == StatusQueued || e.Status == StatusWorking)
	stopIt := StopIntent{SessionID: e.SessionID, TurnID: e.TurnID}
	if shellRunning(e) {
		// A running shell job is stopped as Claude Code stops a `!` job.
		running, stopIt = true, StopIntent{SessionID: e.SessionID, ShellID: e.Shell.ShellID}
	}
	h.disarm()
	h.stopID, h.stopAt, h.stopGrp = e.SessionID, now, h.groupOf(e)
	h.unsay()
	if running {
		return emit(stopIt)
	}
	return nil
}

// terminate asks before stopping the selected session for good: its turns,
// subagents, processes and schedules end and it takes no further input
// (HUB-12). History is kept; archiving still hides it.
func (h *Hub) terminate() tea.Cmd {
	if r := h.selRow(); r != nil && r.kind != rowSession {
		h.say("select a session to terminate")
		return nil
	}
	e := h.selEntry()
	if e == nil {
		return nil
	}
	if h.mine(e.SessionID) {
		h.say("the session you came from stays attached: open it and use /exit, or terminate it from another hub")
		return nil
	}
	id, name := e.SessionID, e.Name
	if name == "" {
		name = id
	}
	text := "Terminate " + name + " for good? enter or y to terminate · esc to cancel · its turns, subagents, processes and schedules stop; history is kept"
	h.confirm = &confirmation{text: text, run: func() tea.Cmd {
		return emit(TerminateIntent{SessionID: id, Name: name})
	}}
	return nil
}

// removeGroup is Ctrl+X on a group header (Claude Code): the first press
// arms every row of the group (each reads `ctrl+x again to remove`), a
// second press within 2 s removes them all, the session the view was
// opened from included (2.1.358, live: a `Needs input` group holding only
// that session offers `ctrl+x to remove all`, arms its row and removes
// it; sxh left it out). That session is let go as Ctrl+X twice on its
// own row lets it go: kept, and resumable.
func (h *Hub) removeGroup(r *listRow, now time.Time) tea.Cmd {
	ids := h.removable(r.sec)
	if len(ids) == 0 {
		return nil // Claude Code: nothing to remove, nothing said
	}
	if h.stopSec == r.sec && now.Sub(h.stopAt) < stopArm {
		h.disarm()
		h.unsay()
		return emit(DeleteManyIntent{SessionIDs: ids, Label: r.label})
	}
	h.disarm()
	h.stopSec, h.stopAt = r.sec, now
	h.unsay()
	if h.collapsed(r.sec) {
		h.sayFor(noteArm, keyName(dialogs.Env{}, ActStop)+" again to remove "+plural(len(ids), "session")+" in "+r.label, stopArm)
	}
	return nil
}

// move steps the selection over the listed rows: headers included,
// except while the peek is open (↑/↓ then peek the adjacent sessions).
func (h *Hub) move(d int) {
	rows := h.syncSel()
	i := indexKey(rows, h.sel)
	if i < 0 {
		return
	}
	for j := i + d; j >= 0 && j < len(rows); j += d {
		if h.peekOpen && rows[j].kind == rowHeader {
			continue
		}
		h.selectKey(rows[j].key)
		return
	}
	h.follow() // at the edge: the key still chose this row
}

// jumpGroup moves to the next or previous group header (Alt+↑/↓).
func (h *Hub) jumpGroup(next bool) {
	rows := h.syncSel()
	i := indexKey(rows, h.sel)
	if i < 0 {
		return
	}
	if next {
		for j := i + 1; j < len(rows); j++ {
			if rows[j].kind == rowHeader {
				h.selectKey(rows[j].key)
				return
			}
		}
		return
	}
	for j := i - 1; j >= 0; j-- {
		if rows[j].kind == rowHeader {
			h.selectKey(rows[j].key)
			return
		}
	}
}

func indexKey(rows []listRow, key string) int {
	for i := range rows {
		if rows[i].key == key {
			return i
		}
	}
	return -1
}

// firstSession is the first session row's key (the first row when there
// is none).
func firstSession(rows []listRow) string {
	for _, r := range rows {
		if r.kind != rowHeader {
			return r.key
		}
	}
	if len(rows) > 0 {
		return rows[0].key
	}
	return ""
}

// ---- view ----

// Cursor places the terminal cursor on the focused input's caret: the
// dispatch input, or the reply inside the peek. It is where the last View
// put it (the app calls View first); a size View has not drawn is drawn.
func (h *Hub) Cursor(env dialogs.Env, w, hgt int) (int, int, bool) {
	if h.cur.w != w || h.cur.h != hgt {
		h.View(env, w, hgt)
	}
	if !h.cur.ok {
		return 0, 0, false
	}
	return max(min(h.cur.x, w-1), 0), max(min(h.cur.y, hgt-1), 0), true
}

// inputCap is the most rows the dispatch input grows to: the
// conversation composer's rule (plan D16), max(3, rows/3).
func inputCap(hgt int) int { return max(3, hgt/3) }

// replyCap is the most rows the reply grows to inside a peek of maxH rows.
func replyCap(maxH int) int { return max(1, min(5, (maxH-2)/2)) }

// View implements dialogs.Dialog. Bottom up: the footer, an optional hint
// row, a rule, the dispatch input (one row per line, up to inputCap), a
// rule; above them the peek, and the header and list in what is left
// (the list shrinks as the input grows).
func (h *Hub) View(env dialogs.Env, w, hgt int) []string {
	th, g := env.Theme, env.Glyphs
	now := env.Now
	if now.After(h.now) {
		h.now = now // the list holds an armed row in its group until the arm ends
	}
	h.cur.w, h.cur.h, h.cur.ok = w, hgt, false
	if h.out != nil {
		// The output view of a shell job takes the whole screen.
		lines := h.out.lines(w, hgt)
		h.cur.x, h.cur.y, h.cur.ok = h.out.cursor()
		return lines
	}
	h.frame = frameMemo{on: true}
	defer func() { h.frame = frameMemo{} }()
	h.syncSel() // before the footer: it reads the selection
	// Claude Code's bottom: the dispatch input between two rules, which
	// Ctrl+F turns into the name filter (`⌕ n:`); the peek panel takes
	// the place of all three.
	in, cx, cy := h.inputLines(env, w, inputCap(hgt))
	if h.mode == "find" {
		in, cx, cy = h.findLine(env, w)
	}
	peekFits := h.peekOpen && hgt >= 8
	var bottom []string
	if !peekFits {
		// Claude Code 2.1.341 draws the agents view's rules dim (SGR 2),
		// not in the conversation's rule colour.
		rule := theme.Spec{Faint: true}.Render(layout.Rule(w, g.Rule))
		bottom = []string{rule}
		bottom = append(bottom, in...)
		bottom = append(bottom, rule)
	}
	h.syncMentions()
	menu, slash := []string(nil), []string(nil)
	if h.pick != nil {
		bottom, cy = h.pickerView(env, w), -1
	} else if slash = h.slashMenuView(env, w, hgt); slash == nil && h.menuOpen() {
		menu = h.in.MenuView(w, min(8, max(hgt/3, 3)))
	}
	switch {
	case h.pick != nil:
		// The picker takes the input, hint and footer rows.
	case len(menu) > 0:
		bottom = append(bottom, menu...) // the "/" or "@" completions take the hint and footer rows
	case h.confirm != nil:
		bottom = append(bottom, "  "+th.Render(theme.Warning, term.TruncateWith(arrows(g, h.confirm.text), w-2, g.Ellipsis)))
	case h.Notice(now) != "":
		tok := theme.Subtle
		if n, _ := h.notes.At(now); n.Tag == tagError {
			tok = theme.Error // Claude Code's error line (setError)
		}
		bottom = append(bottom, "  "+th.Render(tok, term.Truncate(arrows(g, term.Sanitize(h.Notice(now), term.Inline)), w-2)))
	}
	if len(menu) == 0 && h.pick == nil && slash == nil {
		switch {
		case h.shortcuts && h.confirm == nil && !h.helpOpen:
			bottom = append(bottom, h.shortcutsView(env, w)...)
		case h.confirm == nil && h.noticeTakesFooter(now):
			// Claude Code 2.1.337: a notice takes the footer's row
			// (`Too short. Describe the task`, `That session was
			// stopped`), the hints come back when it leaves.
		default:
			bottom = append(bottom, h.footer(env, w))
		}
	}
	top := 0 // rows above the upper rule
	if slash != nil {
		// Claude Code 2.1.341 (live): the "/" menu stands above the
		// input with an empty row under it, the list giving way, and
		// the footer's row stays empty (a notice keeps it).
		if len(bottom) == 2+len(in) {
			bottom = append(bottom, "")
		}
		top = len(slash) + 1
		bottom = append(append(append([]string{}, slash...), ""), bottom...)
	}
	if hgt < 12 && len(bottom) > hgt-1 {
		// Claude Code 2.1.341 (live, captures cc-2.1.341/small): the
		// screen's first row stays empty; the bottom rows are cut from
		// their end (the footer, the lower rule, the input, the rule).
		bottom = bottom[:max(hgt-1, 0)]
		if cy >= 0 && 1+cy >= len(bottom) {
			cy = -1
		}
	}
	avail := max(hgt-len(bottom), 0)
	if !h.peekOpen && cy >= 0 && (h.mode == "" || h.mode == "find") {
		h.cur.x, h.cur.y, h.cur.ok = cx, avail+top+1+cy, true
	}

	head, nh, nn := h.header(env, w, hgt)
	var peek []string
	if peekFits {
		maxPeek := hgt * 2 / 5
		if hgt < 24 {
			maxPeek = avail - len(head)
		}
		maxPeek = min(max(maxPeek, 5), avail)
		if maxPeek >= 3 {
			var px, py int
			peek, px, py = h.peekView(env, w, maxPeek)
			if py >= 0 {
				h.cur.x, h.cur.y, h.cur.ok = px, avail-len(peek)+py, true
			}
		}
	}
	scrollList := false
	listCap := 1 << 30
	if nat, ok := h.naturalList(env, w, now); ok && len(peek) == 0 && h.mode != "form" && !h.helpOpen && len(head)+nat > avail {
		// Claude Code 2.1.341 (live, hub-footer-menu.txt): a short list
		// keeps its rows and the header gives way from the top, one
		// row always left; a list taller than the rest scrolls to the
		// selected row (captures cc-2.1.341/small).
		keep := nat
		if one := h.loneRow(h.syncSel()); one != nil {
			// One session (the explained sections): the sections under
			// the session give way before the header, "Completed" then
			// "Working" (live, 80 columns from 27 rows down; captures
			// cc-2.1.341/small); the paragraph stays.
			vis := append([]string(nil), h.visible...)
			all := h.emptyView(env, w, 1<<10, one, now)
			h.visible = vis
			minL := nat
			for i, l := range all {
				if strings.HasPrefix(term.StripANSI(l), env.Glyphs.Prompt+" ") {
					minL = i + 1 + 1 + len(term.Wrap(h.emptyText(), max(w-4, 10))) + 1
					break
				}
			}
			if avail >= minL {
				// Down to the session row, its blank and the
				// paragraph, the header going wholly (80x12).
				listCap = min(nat, max(minL, avail-len(head)))
				head = clipHead(head, nh, nn, avail-listCap)
			} else {
				head = clipHead(head, nh, nn, 1)
			}
		} else {
			head = clipHead(head, nh, nn, max(avail-keep, 1))
		}
		scrollList = nat > avail-1 && len(h.entries) > 0 && h.loneRow(h.syncSel()) == nil
	} else if nn > 0 && hgt < 16 {
		head = append(head[:len(head)-nn-2], "")
	}
	if len(head) > avail-len(peek) {
		head = head[:max(avail-len(peek), 0)]
	}
	room := avail - len(head) - len(peek)
	var list []string
	switch {
	case h.mode == "form" && h.form != nil && room > 0:
		var fx, fy int
		list, fx, fy = h.formView(env, w, room)
		if fy >= 0 {
			h.cur.x, h.cur.y, h.cur.ok = fx, len(head)+fy, true
		}
	case h.helpOpen && room > 0:
		list = h.helpView(env, w, room)
	case scrollList && room > 0 && !h.peekOpen:
		h.renY = -1
		list = h.scrolledList(env, w, room, now)
	case room > 0 && !(h.peekOpen && hgt < 24):
		h.renY = -1
		var rx int
		list, rx = h.listView(env, w, room, now)
		if len(list) > listCap {
			list = list[:listCap]
		}
		// The rename field draws its own caret (an inverse cell, as
		// Claude Code): the terminal cursor stays hidden.
		_ = rx
	}
	out := append([]string{}, head...)
	out = append(out, list...)
	for len(out) < avail-len(peek) {
		out = append(out, "")
	}
	out = append(out[:avail-len(peek)], peek...)
	out = append(out, bottom...)
	return layout.Fit(out, w, hgt)
}

// header renders Claude Code 2.1.341's agents view header (HUB-16): the
// logo (from 70 columns) beside the product and version, the new
// sessions line with the workspace (on its own row when it does not fit
// beside it) and the counts; only the counts when the list needs the
// rows (compactHeader).
func (h *Hub) header(env dialogs.Env, w, hgt int) (head []string, nh, nn int) {
	th, g := env.Theme, env.Glyphs
	sep := " " + g.Sep + " "
	counts := h.countsLine()
	if h.err != "" {
		counts += sep + "sxh-daemon unreachable: " + h.err
	} else if !h.o.Live && !h.loading {
		counts += sep + "refreshing every 2s"
	}
	var lines []string
	if h.compactHeader(hgt) {
		lines = []string{th.Render(theme.Subtle, term.Truncate(counts, w))}
	} else {
		logoW := 0
		for _, l := range g.Logo {
			logoW = max(logoW, term.Width(l))
		}
		const gap = 2
		logo := logoW > 0 && w >= 70
		tw := w
		if logo {
			tw = w - logoW - gap
		}
		ver := ""
		if h.o.Version != "" {
			ver = "v" + strings.TrimPrefix(h.o.Version, "v")
		}
		if h.o.DaemonVersion != "" {
			if ver != "" {
				ver += sep
			}
			ver += "sxh-daemon v" + strings.TrimPrefix(h.o.DaemonVersion, "v")
		}
		product := theme.Spec{Bold: true}.Render("sxh")
		if ver != "" {
			product += " " + th.Render(theme.Subtle, term.TruncateWith(ver, max(tw-4, 1), g.Ellipsis))
		}
		texts := []string{product}
		ns := h.newSessionsText(sep, tw)
		// The folder under the home directory reads `~/ws/proj`, as in
		// Claude Code 2.1.358 (live); sxh drew the whole path.
		cwd := term.HomeRel(nonEmpty(h.def.Workspace, h.o.Workspace), h.o.Home)
		ownRow := cwd != "" && term.Width(h.newSessionsFull(sep))+3+term.Width(cwd) > tw
		switch {
		case cwd == "":
			texts = append(texts, th.Render(theme.Subtle, ns))
		case ownRow:
			texts = append(texts, th.Render(theme.Subtle, ns), th.Render(theme.Subtle, term.ElidePath(cwd, max(tw, 1))))
		default:
			texts = append(texts, th.Render(theme.Subtle, ns+sep+term.ElidePath(cwd, max(tw-3-term.Width(ns), 1))))
		}
		texts = append(texts, th.Render(theme.Subtle, term.TruncateWith(counts, tw, g.Ellipsis)))
		n := len(texts)
		if logo {
			n = max(n, len(g.Logo))
		}
		for i := range n {
			l := ""
			if logo {
				mark := ""
				if i < len(g.Logo) {
					mark = g.Logo[i]
				}
				l = th.Render(theme.Accent, mark) + strings.Repeat(" ", logoW-term.Width(mark)+gap)
			}
			if i < len(texts) {
				l += texts[i]
			}
			lines = append(lines, strings.TrimRight(l, " "))
		}
	}
	for i, l := range lines {
		lines[i] = term.Truncate(l, w)
	}
	// Claude Code 2.1.341 leaves the screen's first row empty.
	nh = len(lines)
	lines = append([]string{""}, lines...)
	if b := h.movedNotice(sep); b != "" {
		// Claude Code wraps it at words within both margins (live, 100
		// columns: "… to exit and" / "end it").
		lines = append(lines, "")
		for _, l := range term.WrapWords(b, max(w-4, 10)) {
			lines = append(lines, "  "+th.Render(theme.Subtle, strings.TrimRight(l, " ")))
			nn++
		}
	}
	return append(lines, ""), nh, nn
}

// scrolledList draws the whole list and keeps room rows of it around
// the selected row, the row under it included, as Claude Code 2.1.341's
// list scrolls on a short screen (`Working` / `❯ ✻ ok.` / empty).
func (h *Hub) scrolledList(env dialogs.Env, w, room int, now time.Time) []string {
	all, _ := h.listView(env, w, 1<<10, now)
	vis := append([]string(nil), h.visible...)
	if len(all) <= room {
		return all
	}
	at := len(all) - 1
	for i, l := range all {
		if strings.HasPrefix(term.StripANSI(l), env.Glyphs.Prompt+" ") {
			at = i
			break
		}
	}
	start := min(max(at+2-room, 0), len(all)-room)
	h.visible = vis
	return all[start : start+room]
}

// clipHead keeps the last n rows of the header block (an empty row, nh
// header rows, then an empty row, nn notice rows and an empty row when
// there is a notice, and a last empty row), as Claude Code 2.1.341 cuts
// it from the top when the list needs the rows: a notice cut in part
// leaves empty rows, and so does a header with one row left.
func clipHead(head []string, nh, nn, n int) []string {
	if n >= len(head) {
		return head
	}
	cut := len(head) - n
	out := append([]string{}, head[cut:]...)
	blank := func(from, to int) { // head indexes [from, to)
		for i := max(from, cut); i < to; i++ {
			out[i-cut] = ""
		}
	}
	if left := 1 + nh - cut; left > 0 && left < 2 {
		blank(1, 1+nh)
	}
	if nn > 0 {
		start := 1 + nh + 1
		if cut > start {
			blank(start, start+nn)
		}
	}
	return out
}

// naturalList is the list's height when nothing folds, and whether it
// gives way to the header (Claude Code 2.1.341: a list that fits on its
// own, or one session in the explained sections; the explained sections
// without a session keep the header first).
func (h *Hub) naturalList(env dialogs.Env, w int, now time.Time) (int, bool) {
	if len(h.entries) == 0 || h.mode == "find" {
		return 0, false
	}
	rows := h.syncSel()
	if len(rows) == 0 {
		return 0, false
	}
	if one := h.loneRow(rows); one != nil {
		n := 0
		for _, g := range []Group{GroupNeedsYou, GroupRunning, GroupIdle} {
			n += 2 + len(term.Wrap(groupHelp[g], max(w-4, 10)))
		}
		n += 1 + len(term.Wrap(h.emptyText(), max(w-4, 10))) + 1
		return n, true
	}
	if len(rows) > 40 {
		return 0, false
	}
	vis := append([]string(nil), h.visible...)
	lines, _ := h.listView(env, w, 1<<10, now)
	h.visible = vis
	return len(lines), true
}

// compactHeader is Claude Code 2.1.341's rule (agents view `Zs`): the
// header shrinks to the counts line when fewer than 3 completed rows
// would fit beside the live rows, their section headers and the view's
// fixed rows (rows - 8 - 4 - live rows - (2 per section - 1) < 3).
func (h *Hub) compactHeader(hgt int) bool {
	n, r, c := h.Counts()
	sections := 0
	for _, k := range []int{n, r, c} {
		if k > 0 {
			sections++
		}
	}
	return hgt-8-4-(n+r)-max(0, sections*2-1) < 3
}

// newSessionModel is the model new sessions start on, by name.
func (h *Hub) newSessionModel() string {
	m := nonEmpty(h.def.Model, h.o.Model)
	if h.o.ModelName != nil && m != "" {
		if name, ok := h.o.ModelName(m); ok && name != "" {
			return name
		}
	}
	return nonEmpty(m, "default model")
}

// newSessionEffort is the effort new sessions start at ("" for a model
// that takes none): the one /effort set here, else the model's default.
func (h *Hub) newSessionEffort() string {
	def := h.o.Effort
	if h.o.EffortFor != nil {
		def = h.o.EffortFor(nonEmpty(h.def.Model, h.o.Model))
		if def == "" {
			return ""
		}
	}
	return nonEmpty(h.def.Effort, def)
}

// newSessionsFull is Claude Code's `New sessions: Opus 5.5 · medium
// effort` (` · ultracode` when new sessions start in it).
func (h *Hub) newSessionsFull(sep string) string {
	return "New sessions: " + h.newSessionModel() + h.newSessionsTail(sep, true)
}

func (h *Hub) newSessionsTail(sep string, effort bool) string {
	t := ""
	if e := h.newSessionEffort(); effort && e != "" {
		t += sep + e + " effort"
	}
	if h.o.Ultracode {
		t += sep + "ultracode"
	}
	return t
}

// newSessionsText fits the line to w as Claude Code does (`Uf`): the
// whole line, then without `New sessions: `, then without the effort,
// then the model cut to w.
func (h *Hub) newSessionsText(sep string, w int) string {
	m := h.newSessionModel()
	for _, c := range []string{h.newSessionsFull(sep), m + h.newSessionsTail(sep, true), m + h.newSessionsTail(sep, false)} {
		if term.Width(c) <= w {
			return c
		}
	}
	return term.Truncate(m, max(w, 1))
}

// movedNotice is Claude Code's line over the list of a hub opened from
// the session the client started in (agents view 2.1.341): `Your session
// moved to the background · enter to open · esc to return · ctrl+c twice
// to exit`, ending ` and end it` for a session that never got a prompt
// (leaving deletes it), ` and keep it running` while it works,
// and with nothing once it finished. "" for a root hub and for a hub
// opened from a session the user reached through a hub.
func (h *Hub) movedNotice(sep string) string {
	if !h.o.Moved || h.o.Root || h.o.CameFrom == "" {
		return ""
	}
	// Claude Code 2.1.341's wording, live (captures cc-2.1.341/slash-a-l
	// hub-notice-*.txt): `… ctrl+c twice to exit and end it` for a
	// session that never got a prompt (a fresh session, ← at once),
	// `… and keep it running` for one at work or idle after a turn
	// (under Needs input), plain `… ctrl+c twice to exit` for one that
	// stopped (Completed). The 2.1.341 string table holds ` and keep it
	// running` next to `Your session moved to the backg…`; 2.1.337 had
	// `enter opens it · esc returns to it · ctrl+c twice exits` with
	// ` and ends it` / ` and it keeps running`.
	b := "Your session moved to the background" + sep + "enter to open" + sep + "esc to return" + sep + "ctrl+c twice to exit"
	e := h.entries[h.o.CameFrom]
	switch {
	case e == nil:
	case h.endOnExit() != "":
		b += " and end it"
	case groupOf(e) == GroupRunning || (groupOf(e) == GroupNeedsYou && !e.fresh && e.Status != StatusFailed && e.Status != StatusInterrupted):
		b += " and keep it running"
	}
	return b
}

// endOnExit is the session that leaving sxh from this hub ends: the one
// the hub was opened from when it never got a prompt and no other client
// is attached to it (Claude Code deletes such a session on exit).
func (h *Hub) endOnExit() string {
	if !h.o.Moved || h.o.Root {
		return ""
	}
	e := h.entries[h.o.CameFrom]
	if e == nil || !e.fresh || h.others(e) > 0 {
		return ""
	}
	return e.SessionID
}

// helpView lists the hub keys from the keymap (rebindings included).
func (h *Hub) helpView(env dialogs.Env, w, room int) []string {
	th := env.Theme
	out := []string{"  " + th.Render(theme.TextStrong, "Agent hub keys") + th.Render(theme.Subtle, "  any key closes")}
	kw := 0
	type line struct{ keys, desc string }
	var ls []line
	for _, b := range hubBindings {
		keys := b.keys
		if env.Keys != nil {
			if k := env.Keys.KeysFor(Context, b.a); len(k) > 0 {
				keys = k
			}
		}
		if b.a == ActOpenNth && len(keys) > 2 {
			keys = []string{keys[0] + "…" + keys[len(keys)-1]}
		}
		k := strings.Join(keys, " / ")
		kw = max(kw, term.Width(k))
		ls = append(ls, line{k, b.desc})
	}
	kw = min(kw, w/3)
	for _, l := range ls {
		out = append(out, "  "+th.Render(theme.Suggestion, term.PadRight(term.Truncate(arrows(env.Glyphs, l.keys), kw), kw))+"  "+
			th.Render(theme.Subtle, term.TruncateWith(l.desc, max(w-kw-4, 4), env.Glyphs.Ellipsis)))
	}
	out = append(out, "  "+th.Render(theme.Subtle, term.TruncateWith("In the peek: a approve · s approve for the session · r reject · c comment · digits pick an option", w-2, env.Glyphs.Ellipsis)))
	if len(out) > room {
		out = out[:room]
	}
	return out
}

// countsLine is Claude Code's `1 awaiting input · 2 working · 3
// completed`, zeros left out, `nothing running` when there is no session
// at all (HUB-04).
func (h *Hub) countsLine() string {
	if h.loading {
		return "refreshing…"
	}
	n, r, c := h.Counts()
	var parts []string
	if n > 0 {
		parts = append(parts, itoa(n)+" awaiting input")
	}
	if r > 0 {
		parts = append(parts, itoa(r)+" working")
	}
	if c > 0 {
		parts = append(parts, itoa(c)+" completed")
	}
	if len(parts) == 0 {
		return "nothing running"
	}
	return strings.Join(parts, " · ")
}

// Title is the terminal title (HUB-04), Claude Code's `N awaiting input ·
// claude agents` with sxh's name.
func (h *Hub) Title() string {
	n, _, _ := h.Counts()
	if n > 0 {
		return itoa(n) + " awaiting input · sxh agents"
	}
	return "sxh agents"
}

var groupHelp = map[Group]string{
	GroupNeedsYou: "Sessions that have a question or need your decision land here",
	// Claude Code 2.1.341's fixed text: shown whatever the isolation
	// (after /isolate shared or ask too), as Claude Code shows it.
	GroupRunning: "Sessions at work, even after you exit. New ones default to a git worktree",
	GroupIdle:    "Finished sessions wait here for you to review",
}

// listView renders the groups into room rows, keeping Pinned, Needs
// input and Working before Completed and folding the rest into `… N more`
// (HUB-16). It records the session rows drawn (Alt+1..9) and returns the
// caret column of an in-place rename (its line in h.renY).
func (h *Hub) listView(env dialogs.Env, w, room int, now time.Time) ([]string, int) {
	th, g := env.Theme, env.Glyphs
	h.visible = h.visible[:0]
	if room <= 0 {
		return nil, 0
	}
	if len(h.entries) == 0 {
		return h.emptyView(env, w, room, nil, now), 0
	}
	rows := h.syncSel()
	if len(rows) == 0 {
		// Claude Code 2.1.358 (live): `No sessions match "s:done"`.
		return []string{"  " + th.Render(theme.Subtle, `No sessions match "`+h.filter+`"`)}, 0
	}
	if one := h.loneRow(rows); one != nil {
		h.nameW = h.nameWidth(env, rows, w)
		// Claude Code 2.1.341 (live, hub-footer-menu.txt): with one
		// session the view still explains its sections, the row under
		// its own.
		return h.emptyView(env, w, room, one, now), 0
	}
	type block struct {
		head listRow
		rows []listRow
		prio int // 0: always kept (pinned, needs input, working), 1: workspaces, 2: folds first
	}
	var blocks []block
	for _, r := range rows {
		if r.kind == rowHeader {
			b := block{head: r, prio: 2}
			switch {
			case r.sec == pinnedSec, r.sec == "needs-you", r.sec == "running":
				b.prio = 0
			case strings.HasPrefix(r.sec, "ws:"):
				b.prio = 1
			}
			blocks = append(blocks, b)
			continue
		}
		blocks[len(blocks)-1].rows = append(blocks[len(blocks)-1].rows, r)
	}
	animated, rx := 0, 0
	shared := h.sharedWorkspaces()
	h.nameW = h.nameWidth(env, rows, w)
	var out []string
	for bi, b := range blocks {
		left := room - len(out)
		if left < 1 {
			break
		}
		// Rows still needed by later, higher-priority blocks.
		reserve := 0
		for _, t := range blocks[bi+1:] {
			if t.prio <= 1 {
				reserve += 2 + min(len(t.rows), 2)
			}
		}
		maxRows := left - 1 - reserve
		if b.prio == 0 {
			maxRows = max(maxRows, min(len(b.rows), left-1))
		}
		maxRows = max(maxRows, 1)
		out = append(out, h.headerRow(env, b.head, w))
		shown := b.rows
		more := 0
		if len(b.rows) > maxRows {
			// Keep the selected row visible.
			start := 0
			if idx := indexKey(b.rows, h.sel); idx >= maxRows-1 {
				start = idx - (maxRows - 2)
			}
			shown = b.rows[start : start+maxRows-1]
			more = len(b.rows) - len(shown)
		}
		for _, r := range shown {
			if len(out) >= room {
				break
			}
			anim := false
			if spinning(r.e, now) && animated < maxAnimating {
				anim = true
				animated++
			}
			if r.kind == rowSession && r.e.SessionID == h.renID && h.mode == "rename" {
				h.renY = len(out)
			}
			out = append(out, h.rowView(env, r, w, now, anim, shared))
			h.visible = append(h.visible, r.key)
		}
		if more > 0 && len(out) < room {
			out = append(out, "    "+th.Render(theme.Subtle, g.Ellipsis+" "+itoa(more)+" more"))
		}
		if len(out) < room {
			out = append(out, "")
		}
	}
	if len(out) > room {
		out = out[:room]
	}
	return out, rx
}

// headerRow draws a group header: its name, a count when collapsed, and
// the selection marker.
func (h *Hub) headerRow(env dialogs.Env, r listRow, w int) string {
	th, g := env.Theme, env.Glyphs
	marker := "  "
	if h.marked(r.key) {
		marker = th.Render(theme.Suggestion, g.Prompt) + " "
	}
	label := term.Sanitize(r.label, term.Inline)
	if strings.HasPrefix(r.sec, "ws:") {
		label = term.ElidePath(label, max(w-20, 10))
	}
	// Claude Code: the name in bold (the selection colour when
	// selected), and the number of rows after a folded group (`Working 1`).
	// Claude Code 2.1.341: bold in the terminal's default colour.
	sp := theme.Spec{}
	if h.marked(r.key) {
		sp = th.Spec(theme.Suggestion)
	}
	sp.Bold = true
	text := sp.Render(label)
	if h.collapsed(r.sec) {
		text += " " + th.Render(theme.Subtle, itoa(r.count))
	}
	return term.Truncate(marker+text, w)
}

// sharedWorkspaces are the workspaces with two or more sessions at work
// (HUB-10: those rows get a `shared` chip).
func (h *Hub) sharedWorkspaces() map[string]bool {
	out := map[string]bool{}
	for ws, c := range h.liveByWorkspace() {
		if c > 1 {
			out[ws] = true
		}
	}
	return out
}

// liveByWorkspace counts the live top-level sessions (waiting or
// running) of each workspace.
func (h *Hub) liveByWorkspace() map[string]int {
	n := map[string]int{}
	for _, e := range h.entries {
		// A shell job is one command, not an agent that edits the
		// workspace: it neither counts nor carries the warning.
		if e.WorkspacePath != "" && e.Kind != "subagent" && e.Shell == nil && h.groupOf(e) <= GroupRunning && e.Status != StatusFailed && e.Status != StatusInterrupted {
			n[filepath.Clean(e.WorkspacePath)]++
		}
	}
	return n
}

// Name column (Claude Code's agents view): as wide as the longest name
// on screen, at least nameMin, at most max(nameCap, w/3); the activity
// takes the rest.
const (
	nameMin = 12
	nameCap = 40
)

// label is a row's name cell text before truncation (without the ` ● n`
// badge of other attached clients).
func (h *Hub) label(env dialogs.Env, r listRow) string {
	e, g := r.e, env.Glyphs
	title := h.memo.sanitize(h.sessionLabel(e))
	if r.kind == rowChild {
		title = term.Sanitize(nonEmpty(e.Description, nonEmpty(e.SubagentType, e.Title())), term.Inline)
		if e.SubagentType != "" && e.Description != "" {
			title = term.Sanitize(e.SubagentType, term.Inline) + ": " + title
		}
	}
	if e.ForkedFrom != "" || e.Kind == "fork" {
		title += " " + g.Fork
	}
	return title
}

// nameWidth sizes the name column for rows at width w.
func (h *Hub) nameWidth(env dialogs.Env, rows []listRow, w int) int {
	widest := nameMin
	for _, r := range rows {
		if r.kind == rowHeader || r.e == nil {
			continue
		}
		indent := 0
		if r.kind == rowChild {
			indent = 2 * r.depth
		}
		badge := 0
		if n := h.others(r.e); n > 0 {
			badge = term.Width(" " + env.Glyphs.Bullet + " " + itoa(n))
		}
		widest = max(widest, h.memo.width(h.label(env, r))+badge+indent)
		if r.kind == rowSession {
			// The retype animation shows the old label's tail: the
			// column holds it until the animation is over.
			if text, _, ok := h.retypeOf(r.e, h.sessionLabel(r.e), env.Now); ok {
				widest = max(widest, term.Width(text)+badge+indent)
			}
		}
	}
	limit := max(nameCap, w/3)
	// Below 80 columns a long name would leave nothing for the activity:
	// keep it room (the 12 columns an activity needs at 40, HUB-16).
	// With Claude Code's labels (an unnamed row has at most 25 columns)
	// the column is Claude Code's at every width.
	if narrow := max(nameMin, w*3/5-8); narrow < limit && !h.o.Intent {
		limit = narrow
	}
	return min(widest, limit)
}

func nonZero(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

// renameField draws the in-place name editor in exactly fw cells: the
// text in the selection colour, the caret as an inverse cell (a blank one
// at the end), and when the text does not fit, a window that ends at the
// caret with … on each clipped side (Claude Code 2.1.336, captures
// agents-hub-parity/cc-02…04b).
func renameField(th *theme.Theme, g *term.GlyphSet, text []rune, cur, fw int) string {
	cur = max(0, min(cur, len(text)))
	rw := func(r rune) int { return term.Width(string(r)) }
	caretCell := " "
	if cur < len(text) {
		caretCell = string(text[cur])
	}
	ell := term.Width(g.Ellipsis)
	start, end := cur, min(cur+1, len(text))
	for s := 0; s <= cur; s++ {
		used := term.Width(caretCell)
		if s > 0 {
			used += ell
		}
		for _, r := range text[s:cur] {
			used += rw(r)
		}
		if used > fw {
			continue
		}
		e := min(cur+1, len(text))
		for e < len(text) && used+rw(text[e]) <= fw {
			used += rw(text[e])
			e++
		}
		if e < len(text) {
			for e > cur+1 && used+ell > fw {
				e--
				used -= rw(text[e])
			}
			if used+ell > fw {
				continue
			}
		}
		start, end = s, e
		break
	}
	style := th.Spec(theme.Suggestion)
	caret := style
	caret.Reverse = true
	var b strings.Builder
	if start > 0 {
		b.WriteString(style.Render(g.Ellipsis))
	}
	if start < cur {
		b.WriteString(style.Render(string(text[start:cur])))
	}
	b.WriteString(caret.Render(caretCell))
	if cur+1 < end {
		b.WriteString(style.Render(string(text[cur+1 : end])))
	}
	if end < len(text) {
		b.WriteString(style.Render(g.Ellipsis))
	}
	out := b.String()
	return out + strings.Repeat(" ", max(fw-term.Width(out), 0))
}

func indexIn(rows []*Entry, id string) int {
	for i, r := range rows {
		if r.SessionID == id {
			return i
		}
	}
	return -1
}

// emptyView explains the hub (HUB-16 empty state), dropping lines from
// the bottom as the height shrinks.
func (h *Hub) emptyView(env dialogs.Env, w, room int, one *listRow, now time.Time) []string {
	th := env.Theme
	var out []string
	rowAt := 0
	for _, g := range []Group{GroupNeedsYou, GroupRunning, GroupIdle} {
		head := "  " + theme.Spec{Bold: true}.Render(g.String())
		if one != nil {
			head = h.headerRow(env, listRow{kind: rowHeader, key: headerKey + g.key(), sec: g.key(), label: g.String()}, w)
		}
		out = append(out, head)
		for _, l := range term.Wrap(groupHelp[g], max(w-4, 10)) {
			out = append(out, "  "+th.Render(theme.Subtle, l))
		}
		if one != nil && one.sec == g.key() {
			rowAt = len(out)
			out = append(out, h.rowView(env, *one, w, now, spinning(one.e, now), h.sharedWorkspaces()))
			h.visible = append(h.visible, one.key)
		}
		out = append(out, "")
	}
	expl := h.emptyText()
	// Claude Code puts its paragraph at the bottom of the list, one
	// empty row above the input. When rows are short it keeps the
	// paragraph and cuts the groups from the bottom, one empty row above
	// it (2.1.341 at 60x20: Working's line and Completed go); the
	// paragraph goes only when it does not fit itself.
	var para []string
	for _, l := range term.Wrap(expl, max(w-4, 10)) {
		para = append(para, "  "+th.Render(theme.Subtle, l))
	}
	if len(out)+len(para)+1 > room {
		if keep := room - len(para) - 2; keep > 0 {
			if one != nil && keep <= rowAt {
				// Claude Code 2.1.341 (live): short of more than two
				// rows, the rows above the session go first.
				out = out[rowAt:]
			}
			out = out[:min(keep, len(out))]
			for len(out) > 0 && out[len(out)-1] == "" {
				out = out[:len(out)-1]
			}
		} else {
			if one != nil && len(para)+1 <= room {
				// Claude Code 2.1.341 (live, one session at 100x8):
				// the paragraph stays, the sections go.
				out = out[:0]
			} else {
				if one != nil && len(para) <= room {
					// Claude Code 2.1.341 (live, one session at 80x8):
					// the paragraph alone, no row under it.
					return para
				}
				if len(out) > room {
					out = out[:room]
				}
				return out
			}
		}
	}
	for len(out)+len(para)+1 < room {
		out = append(out, "")
	}
	return append(append(out, para...), "")
}

// emptyText is Claude Code 2.1.341's paragraph under the explained
// sections (capture 83), "sxh" for "Claude".
func (h *Hub) emptyText() string {
	if h.loading {
		return "Loading sessions from sxh-daemon…"
	}
	return "A different way to work with sxh: hand off a bigger task than you would chat through, and sxh organizes it in the sections above so you know when it needs you."
}

// loneRow is the only session row when the list holds one session in
// the state view (no pin, filter or workspace grouping): Claude Code then
// draws it inside the empty view's sections.
func (h *Hub) loneRow(rows []listRow) *listRow {
	if h.mode == "find" {
		return nil
	}
	var one *listRow
	for i := range rows {
		switch rows[i].kind {
		case rowHeader:
			if rows[i].sec != GroupNeedsYou.key() && rows[i].sec != GroupRunning.key() && rows[i].sec != GroupIdle.key() {
				return nil
			}
		case rowSession:
			if one != nil {
				return nil
			}
			one = &rows[i]
		default:
			return nil
		}
	}
	return one
}

// rowView renders one row (HUB-05).
func (h *Hub) rowView(env dialogs.Env, r listRow, w int, now time.Time, animate bool, shared map[string]bool) string {
	th, g := env.Theme, env.Glyphs
	e := r.e
	grp := h.groupOf(e)
	marker := "  "
	if h.marked(r.key) {
		marker = th.Render(theme.Suggestion, g.Prompt) + " "
	}
	indent := ""
	if r.kind == rowChild {
		indent = strings.Repeat("  ", r.depth)
	}
	glyph, tok := rowGlyph(e, grp, g, h.o.Motion, now, animate, h.marked(r.key))
	if tok == theme.Success && glyph != "∙" && glyph != "." && h.retired(e, now) {
		// Claude Code retires a finished session's idle worker after an
		// hour: its ✻ becomes ∙, the colour stays.
		glyph = "∙"
		if g.ASCII {
			glyph = "."
		}
	}
	titleW := max(nonZero(h.nameW, nameMin)-len(indent), 6)
	title := h.label(env, r)
	typed := -1
	if r.kind == rowSession {
		if text, n, ok := h.retypeOf(e, title, now); ok {
			// typed: the columns of the typed part (the title may
			// still be cut to the name column).
			title, typed = text, term.Width(text[:n])
		}
	}
	if n := h.others(e); n > 0 {
		// HUB-05: other clients attached right now (` ● n`).
		badge := " " + g.Bullet + " " + itoa(n)
		title = term.TruncateWith(title, max(titleW-term.Width(badge), 3), g.Ellipsis) + badge
	}
	title = term.PadRight(term.TruncateWith(title, titleW, g.Ellipsis), titleW)
	// Claude Code: the selected row's name in the selection colour, the
	// others dim; the session you came from bold and not dimmed.
	paint := func(s string) string { return th.Render(theme.Subtle, s) }
	switch {
	case h.marked(r.key) && e.SessionID == h.cameFrom() && h.o.Intent:
		paint = func(s string) string { return th.Spec(theme.Suggestion).Merge(theme.Spec{Bold: true}).Render(s) }
	case h.marked(r.key):
		paint = func(s string) string { return th.Render(theme.Suggestion, s) }
	case r.key == h.sel:
		// selected while a task is typed: no marker, the name undimmed
		paint = func(s string) string { return s }
	case e.SessionID == h.cameFrom() && h.o.Intent:
		// Claude Code 2.1.337: bold in the default colour.
		paint = func(s string) string { return theme.Spec{Bold: true}.Render(s) }
	case e.SessionID == h.cameFrom():
		paint = func(s string) string { return th.RenderMerged(s, theme.TextStrong) }
	}
	if head := term.TruncateWith(title, max(typed, 0), ""); typed >= 0 && strings.HasPrefix(title, head) {
		// The retype animation: the typed part in the row's colour, the
		// rest of the old label dim.
		title = paint(head) + th.Render(theme.Subtle, title[len(head):])
	} else {
		title = paint(title)
	}
	if r.kind == rowSession && h.mode == "rename" && e.SessionID == h.renID {
		// Ctrl+R: the name cell is the editor (Claude Code: same column,
		// selection colour, inverse caret cell, … where it scrolls).
		title = renameField(th, g, []rune(h.ren.Value()), h.ren.Cursor(), titleW)
	}
	age := rowAge(e, grp, now)
	if at := h.movedAt(e.SessionID); r.kind == rowSession && at.After(e.CreatedAt) && !now.Before(at) && ageTicks(e, grp) {
		age = FormatAge(now.Sub(at))
	}
	// Right part: chips, children, workspace, cost, age.
	var right []string
	if grp == GroupNeedsYou {
		if c := reasonChip(e); c != "" {
			right = append(right, th.Render(theme.Warning, c))
		}
	}
	if r.kind == rowSession && e.Shell == nil && shared[filepath.Clean(e.WorkspacePath)] && grp <= GroupRunning {
		right = append(right, th.Render(theme.Warning, "shared"))
	}
	if e.Children > 0 && r.kind == rowSession {
		kids := "↳" + itoa(e.Children)
		if e.ChildrenRunning > 0 {
			kids += " (" + itoa(e.ChildrenRunning) + " running)"
		}
		right = append(right, th.Render(theme.Subtle, kids))
	}
	if w >= 160 && r.kind == rowSession {
		right = append(right, th.Render(theme.Subtle, term.PadRight(term.ElidePath(nonEmpty(e.WorkspacePath, "-"), 24), 24)))
	}
	u := e.SubtreeUsage
	if u == nil {
		u = e.Usage
	}
	// No token count: Claude Code's rows have none (2.1.358, live: name,
	// activity and age at every width) and no requirement asks for one;
	// the cost stays (HUB-05).
	if w > 100 {
		if c := costText(u); c != "" {
			right = append(right, th.Render(theme.Subtle, c))
		}
	}
	right = append(right, th.Render(theme.Subtle, term.PadLeft(age, 4)))
	rightS := strings.Join(right, "  ")
	left := marker + indent + th.Render(tok, glyph) + " " + title + "  "
	avail := w - term.Width(left) - term.Width(rightS) - 2
	act := h.activityOf(e, grp, r.key, now)
	if word := stateWord(e, grp, now); word != "" && r.kind == rowSession && h.prefs.GroupBy == GroupByWorkspace {
		// The directory view has no state headers: each row says its
		// state (Claude Code 2.1.358, live: `Working · starting…`,
		// `Idle · OK.`, `Needs input · approve Bash: touch f.txt`,
		// `Done · all finished`, `Stopped · stopped`, `Failed · …`).
		if act == "" {
			act = word
		} else {
			act = word + " " + g.Sep + " " + act
		}
	}
	actTok := theme.Subtle
	if arm := h.armText(env, r, now); arm != "" {
		act, actTok = arm, theme.Error
	}
	activity := ""
	// Activity only when at least 12 characters fit (HUB-16), or on wider
	// screens however little fits.
	if avail >= 12 || (avail > 0 && w >= 80) {
		activity = th.Render(actTok, term.TruncateWith(term.Sanitize(act, term.Inline), avail, g.Ellipsis))
	}
	pad := w - term.Width(left) - term.Width(activity) - term.Width(rightS)
	line := left + activity + strings.Repeat(" ", max(pad, 1)) + rightS
	if pad < 1 {
		line = term.Truncate(left+activity, w-term.Width(rightS)-1) + " " + rightS
	}
	if f, ok := h.flash[e.SessionID]; ok && now.Before(f.until) {
		sp := th.Spec(f.tok)
		sp.Reverse = true
		return sp.Render(term.StripANSI(line))
	}
	return line
}

// mine reports the session this client is attached to (the one it came
// from, or the one behind a root hub).
func (h *Hub) mine(id string) bool {
	return id != "" && id != h.gone && (id == h.o.CameFrom || id == h.o.Attached)
}

// RemovedOwn records that the session the view was opened from is gone
// (Ctrl+X twice on it, as Claude Code 2.1.341 removes it): its row
// leaves, nothing is attached any more, and Esc leaves sxh with
// `Your session moved to the background. Resume it with: …`.
func (h *Hub) RemovedOwn(id string) {
	h.gone = id
	h.Removed(id)
}

// Gone is the session RemovedOwn removed ("" when none).
func (h *Hub) Gone() string { return h.gone }

// others counts the other clients attached to a session: the daemon counts
// this client too while it is attached to the session it came from.
func (h *Hub) others(e *Entry) int {
	n := e.AttachedClients
	if h.mine(e.SessionID) && n > 0 {
		n--
	}
	return n
}

// costText is the reported cost of a usage ("" when nothing was priced):
// `$0.42`, with `+` when some calls had no price (their cost is unknown).
func costText(u *state.TokenUsage) string {
	if u == nil || u.CostMicroUSD <= 0 {
		return ""
	}
	c := u.CostMicroUSD
	var s string
	switch {
	case c < 10_000:
		s = "<$0.01"
	default:
		cents := (c + 5_000) / 10_000
		s = "$" + itoa(int(cents/100)) + "." + string(rune('0'+cents%100/10)) + string(rune('0'+cents%10))
	}
	if u.UnpricedCalls > 0 {
		s += "+"
	}
	return s
}

// spinFrames is Claude Code's agents-view spinner (2.1.336, `Swt()` off
// Ghostty): six glyphs out and back, one step per spinStep, one shared
// phase for every row.
var spinFrames = []string{"·", "✢", "*", "✶", "✻", "✽", "✽", "✻", "✶", "*", "✢", "·"}

// asciiSpinFrames is the spinner with the ASCII glyph set.
var asciiSpinFrames = []string{"-", "\\", "|", "/"}

// rowGlyph is the state glyph (HUB-05, HUB-15), Claude Code's agents
// view (2.1.337, bundle `Zr` and `yr`; 2.1.351 probed 2026-12-18): the
// spinner while a turn, background agents, background shells or a shell
// job are at work, a steady ✻ for a live session that is quiet or works
// on without a turn (dim), needs you (warning), finished its turn
// (success) or failed (error, its process is live), ∙ for a run that
// left nothing live: a finished shell job (success), a job that failed
// to start or a failed shell job (error), a stopped, interrupted or
// never-run session (dim); ● instead of the spinner with reduced motion.
// A spinning or ● glyph takes the selection colour on the selected row
// and is dim elsewhere, except under Completed, where it keeps the
// group's colour (a finished session whose background shell runs).
func rowGlyph(e *Entry, grp Group, g *term.GlyphSet, motion anim.Motion, now time.Time, animate, selected bool) (string, theme.Token) {
	moving := theme.Subtle
	if selected {
		moving = theme.Suggestion
	}
	// ASCII keeps distinct shapes where colour may be missing: ! needs
	// you, x failed.
	star, dot, need, bad, badStar := "✻", "∙", "✻", "∙", "✻"
	if g.ASCII {
		star, dot, need, bad, badStar = "*", ".", "!", "x", "x"
	} else if loopSession(e) {
		// Claude Code 2.1.337 (bundle `Zr`): a scheduled /loop session
		// takes the spinner's second frame ✢ where others take ✻.
		star, need, badStar = "✢", "✢", "✢"
	}
	spin := func(tok theme.Token) (string, theme.Token) {
		if motion != anim.MotionFull {
			if g.ASCII {
				return "o", tok
			}
			return "●", tok
		}
		frames := spinFrames
		if g.ASCII {
			frames = asciiSpinFrames
		}
		i := int(now.UnixNano()/int64(spinStep)) % len(frames)
		return frames[i], tok
	}
	switch {
	case e.Status == StatusFailed && (e.StartError != "" || e.Shell != nil || !e.working):
		return bad, theme.Error // nothing of the job is left
	case e.Status == StatusFailed:
		// Claude Code: a failed session whose process is live keeps ✻,
		// in the error colour.
		return badStar, theme.Error
	case e.Status == StatusInterrupted || stopped(e):
		return dot, theme.Subtle
	case grp == GroupNeedsYou:
		return need, theme.Warning
	case grp == GroupRunning:
		if !animate && e.Status != StatusStarting && !jobStarting(e, now) {
			return star, theme.Subtle
		}
		return spin(moving)
	}
	if e.Shell != nil {
		return dot, theme.Success // a finished shell job: no process is left
	}
	if e.TurnID == "" || e.ForkedFrom != "" || e.Kind == "fork" {
		return dot, theme.Subtle
	}
	if animate && e.BackgroundShells > 0 {
		// Finished, with a background shell or a monitor still running
		// (Claude Code's worker status shell): the spinner, in the
		// finished row's colour.
		return spin(theme.Success)
	}
	// A session whose turn completed stays resident in sxh-daemon and
	// takes a reply at once: Claude Code's finished session with a live
	// process, a steady ✻ in the success colour (∙ is for a job whose
	// process is gone).
	return star, theme.Success
}

// loopRe is Claude Code's /loop test of a session's intent (`/^\s*\/loop/i`).
var loopRe = regexp.MustCompile(`(?i)^\s*/loop`)

// loopSession reports a session started by /loop (its intent begins
// with the command), Claude Code's `V0n`.
func loopSession(e *Entry) bool { return e.Shell == nil && loopRe.MatchString(e.Intent) }

// jobSample is how long a shell job reads `starting…`: Claude Code
// samples a job's output every two seconds and shows the first sample
// then, whatever the job printed before.
const jobSample = 2 * time.Second

// jobStarting reports a running shell job before its first sample.
func jobStarting(e *Entry, now time.Time) bool {
	return shellRunning(e) && !e.Shell.StartedAt.IsZero() && now.Sub(e.Shell.StartedAt) < jobSample
}

// retireAfter is how long a finished session keeps its ✻: Claude Code
// retires a settled worker that is not attached, not pinned and idle for
// four hours (2.1.341; one hour before), and the row's glyph is ∙ from
// then on.
const retireAfter = 4 * time.Hour

// retired reports a finished session that Claude Code would have retired.
func (h *Hub) retired(e *Entry, now time.Time) bool {
	if e.Shell != nil || e.TurnID == "" || groupOf(e) != GroupIdle || h.pinned(e.SessionID) || e.AttachedClients > 0 || h.mine(e.SessionID) {
		return false
	}
	at := lastActive(e)
	return !at.IsZero() && now.Sub(at) >= retireAfter
}

// cameFrom is the row marked as the one the user came from (bold, `enter
// to return`): the job whose output was last open, else the session the
// hub was opened from.
func (h *Hub) cameFrom() string {
	if h.back != "" {
		return h.back
	}
	return h.o.CameFrom
}

// activityOf is a row's activity at now: activityText, except for what
// depends on the hub's own state (Claude Code's agents view): a shell job
// reads `starting…` until its first sample, a session that never got a
// prompt reads `send a prompt to start`, and the session the hub came
// from, selected, reads its directory until then.
func (h *Hub) activityOf(e *Entry, grp Group, key string, now time.Time) string {
	switch {
	case jobStarting(e, now):
		return startingText
	case e.fresh && e.SessionID == h.o.CameFrom && key == h.sel:
		return filepath.Base(filepath.Clean(e.WorkspacePath))
	case e.fresh:
		return "send a prompt to start"
	case e.awaiting && e.SessionID != h.o.CameFrom:
		// The session moved earlier, seen again after a visit to
		// another one: Claude Code 2.1.358 (live, twice) reads what its
		// job needs there, where it read the last answer before.
		return "send a prompt to start"
	}
	return activityText(e, grp)
}

// activityText is the literal activity of a row (HUB-05).
func activityText(e *Entry, grp Group) string {
	if e.WaitDetail != "" && grp == GroupNeedsYou {
		return e.WaitDetail
	}
	if e.Summary != "" && e.Status == StatusRunning {
		return e.Summary // Claude Code's progress label of a background agent
	}
	if e.Activity != "" {
		return e.Activity
	}
	switch {
	case e.Status == StatusFailed:
		return "failed"
	case e.Status == StatusInterrupted:
		return "interrupted"
	case stopped(e):
		return "stopped" // Claude Code's word (an older daemon sends none)
	case shellRunning(e):
		return "" // a job that printed nothing yet (Claude Code: empty)
	case e.ForkedFrom != "" || e.Kind == "fork":
		return "send a prompt to start"
	case grp == GroupIdle:
		return "idle"
	case e.Status == StatusNeedsInput && e.PendingApprovals > 0:
		return "waiting for approval"
	case e.Status == StatusNeedsInput:
		return "waiting for an answer"
	case e.Status == StatusRunning, e.Status == StatusWorking:
		return "working"
	}
	return e.Status
}

// rowAge is the right-aligned age (server timestamps; HUB-05), as Claude
// Code's agents view counts it: the time since the session was created,
// frozen at its last activity once the turn ended (a finished row shows
// how long it ran and stops ticking).
func rowAge(e *Entry, grp Group, now time.Time) string {
	if e.CreatedAt.IsZero() {
		if since := lastActive(e); !since.IsZero() {
			return FormatAge(now.Sub(since))
		}
		return ""
	}
	end := now
	if grp != GroupRunning && (grp != GroupNeedsYou || e.Status == StatusFailed || e.Status == StatusInterrupted) {
		end = lastActive(e)
	}
	if e.Status == StatusWorking && !e.Busy && e.Job != nil && terminalJob(e.Job.State) {
		// A finished job that works on (a /loop, a pending wake-up):
		// Claude Code's age stops with the job's end.
		end = lastActive(e)
	}
	return FormatAge(end.Sub(e.CreatedAt))
}

// movedSlack is how long after its move a session's last record may be
// dated for the session to count as untouched since.
const movedSlack = 2 * time.Second

// movedAt is when this client moved the session to the background (zero:
// it did not).
func (h *Hub) movedAt(id string) time.Time {
	if h.o.Moved && !h.o.Root && id == h.o.CameFrom {
		return h.o.MovedAt
	}
	if e := h.entries[id]; e != nil && e.awaiting {
		return h.o.MovedEarlier[id]
	}
	return time.Time{}
}

// ageTicks reports a row whose age still counts (rowAge): one under
// Working or waiting under Needs input, not a finished job.
func ageTicks(e *Entry, grp Group) bool {
	if grp != GroupRunning && (grp != GroupNeedsYou || e.Status == StatusFailed || e.Status == StatusInterrupted) {
		return false
	}
	return !(e.Status == StatusWorking && !e.Busy && e.Job != nil && terminalJob(e.Job.State))
}

// FormatAge is the compact age: 41s, 5m, 2h, 3d.
func FormatAge(d time.Duration) string {
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return itoa(int(d/time.Hour)) + "h"
	}
	return itoa(int(d/(24*time.Hour))) + "d"
}

// inputLines draws the dispatch input in at most maxH rows and returns
// the caret cell in them (cy -1: no caret).
func (h *Hub) inputLines(env dialogs.Env, w, maxH int) ([]string, int, int) {
	g := env.Glyphs
	h.in.SetTheme(env.Theme)
	h.in.SetGlyphs(g)
	// Claude Code 2.1.341's placeholder (capture 83-2.1.341-agents-hub-
	// placeholder-caret); `@` is in the ? shortcuts, and a typed `!`
	// names shell mode in the footer (2.1.337 capture 337-cc-27).
	h.in.SetPlaceholder("describe a task for a new session")
	h.inW = w
	// The caret is drawn where the cursor goes: not under an open peek.
	h.in.SetDrawCaret(!h.peekOpen && (h.mode == "" || h.mode == "find"))
	lines, cx, cy := h.in.View(w, maxH)
	if len(lines) == 0 {
		return []string{""}, -1, -1
	}
	return lines, cx, cy
}

// findLine is the input while finding (Ctrl+F), as Claude Code draws its
// name filter in place of the dispatch input (capture 337-cc-find): `⌕`
// dim, `n:` in the selection colour, then the query and the caret. The
// query takes sxh's tokens too (`state:`, `ws:`, `agent:`, `tag:`).
func (h *Hub) findLine(env dialogs.Env, w int) ([]string, int, int) {
	th, g := env.Theme, env.Glyphs
	glass := "⌕"
	if g.ASCII {
		glass = "/"
	}
	label := th.Render(theme.Subtle, glass) + " "
	lw := term.Width(glass) + 1
	h.find.SetTheme(th)
	h.find.SetGlyphs(g)
	h.find.SetPlaceholder("")
	pw := term.Width(g.Prompt) + 1
	fw := max(w-lw, 4) + pw // the composer's own prompt is cut off below
	fl, cx, _ := h.find.View(fw, 1)
	text := ""
	if len(fl) > 0 {
		text = ansi.Cut(fl[0], pw, fw)
	}
	if v := h.find.Value(); findPrefixed(v) && strings.HasPrefix(ansi.Strip(text), v[:2]) {
		// The prefix in the selection colour, as Claude Code draws it.
		text = th.Render(theme.Suggestion, v[:2]) + ansi.Cut(text, 2, fw)
	}
	return []string{term.Truncate(label+text, w)}, lw + max(cx-pw, 0), 0
}

// dispatchMode is the permission mode a new session starts in: the one
// set here (/mode, the /new form), else the view's own. Claude Code
// 2.1.358 (live): a session started from the agents view of a session
// in manual mode (`--permission-mode default`) is in manual mode, from
// one in plan mode in plan mode, from one in auto mode in auto mode.
// sxh started them in the configured default (auto) whatever the view
// showed. A view in "don't ask" mode hands that on too: the configured
// default could be looser. A view in bypass mode hands that on as well
// (2.1.358, live in a scratch folder: the job's flags read
// `--permission-mode bypassPermissions`, and `dontAsk` from a don't-ask
// view; the opened session's footer says so). The new session is never
// looser than the view.
func (h *Hub) dispatchMode() string {
	if h.def.Mode != "" {
		return h.def.Mode
	}
	switch h.o.Mode {
	case "default", "plan", "acceptEdits", "auto", "dontAsk", "bypassPermissions":
		return h.o.Mode
	}
	return ""
}

// footer is the key hint row for the current selection (HUB-11), in
// Claude Code's words and order (agents view 2.1.341, live): the
// window's permission mode first, in its colour (`⏵⏵ auto mode`; none in
// the default mode), then the keys for the selected row, `? for
// shortcuts` last. As there, `space to reply` needs 55 columns and the
// Ctrl+X hint 80; a header reached because its neighbour left offers no
// `ctrl+x to remove all` (see selLoose).
func (h *Hub) footer(env dialogs.Env, w int) string {
	th, g := env.Theme, env.Glyphs
	stop := keyName(env, ActStop)
	var parts []string
	shell := ""
	r := h.selRow()
	mode, modeTok := h.modeIndicator(env)
	withModel := func(p ...string) []string {
		if mode != "" {
			p = append([]string{mode}, p...)
		}
		return p
	}
	armed := h.armed_(env.Now)
	remove := stop + " to remove"
	if armed {
		remove = stop + " to confirm"
	}
	switch {
	case h.helpOpen:
		parts = []string{"any key to close"}
	case h.mode == "rename":
		parts = []string{"enter to save", "esc to cancel"}
	case h.mode == "find":
		// Claude Code 2.1.358 (live): nothing to open when no session
		// matches; a stopped or failed one is resumed.
		switch {
		case r == nil || r.kind != rowSession:
			parts = withModel("esc to clear")
		case resumable(r.e):
			parts = withModel("enter to resume", "esc to clear")
		default:
			parts = withModel("enter to open", "esc to clear")
		}
	case h.peekOpen && h.comment:
		parts = []string{"enter to reject with the comment", "ctrl+enter to approve with it", "esc to drop it"}
	case h.peekOpen:
		parts = []string{"enter to open", "space to close", remove}
		switch {
		case !h.rep.Empty():
			parts = []string{"enter to send", "esc to close", remove}
		case h.peek != nil && len(h.peek.Approvals) > 0:
			parts = []string{"a to approve", "r to reject", "c to comment", "→ to attach", "space to close"}
		case h.peek != nil && len(h.peek.Questions) > 0:
			parts = []string{"1-9 to pick", "enter to answer", "→ to attach", "space to close"}
		}
	case armed:
		parts = []string{remove}
	case h.escArmed(env.Now) && !h.in.Empty():
		parts = []string{"esc again to clear"}
	case h.in.ShellMode():
		parts = withModel()
		if h.in.Value() == "" && r != nil && r.kind == rowSession && r.e.Status != StatusStarting && w >= 80 {
			parts = append(parts, remove)
		}
		shell = "! for shell mode"
	case !h.in.Empty():
		parts = withModel("enter to create", "esc twice to clear", keyName(env, ActFind)+" to find")
	case r != nil && r.kind == rowHeader:
		action := "enter to collapse"
		if h.collapsed(r.sec) {
			action = "enter to expand"
		}
		parts = withModel(action)
		if w >= 80 && !h.selLoose && len(h.removable(r.sec)) > 0 {
			parts = append(parts, stop+" to remove all")
		}
		parts = append(parts, "? for shortcuts")
	case r != nil && r.kind == rowChild:
		parts = withModel("enter to open", "space to peek", "tab to fold", "? for shortcuts")
	case r != nil && h.o.StillRunning && r.kind == rowSession && r.e.SessionID == h.cameFrom():
		parts = []string{"session still running", stop + " to stop", "enter to return", "? for shortcuts"}
	case r != nil:
		enter := "enter to open"
		if resumable(r.e) {
			// Claude Code 2.1.358 (live): a stopped job (`claude stop`)
			// and a failed one read `enter to resume`.
			enter = "enter to resume"
		}
		if r.e.SessionID == h.cameFrom() {
			enter = "enter to return" // Claude Code's word for the session you came from
		}
		parts = withModel(enter)
		if w >= 55 {
			if h.o.Intent && (r.e.PendingApprovals > 0 || r.e.ChildrenNeedingInput > 0) {
				// Claude Code: a row that waits for an approval (its
				// own or a subagent's: `approve Bash: …`). A question
				// or a prompt reads `space to reply`.
				parts = append(parts, "space to see more")
			} else {
				parts = append(parts, "space to reply")
			}
		}
		if w >= 80 && r.e.Status != StatusStarting {
			parts = append(parts, remove) // the attached session too (Claude Code 2.1.341)
		}
		if r.e.Children > 0 {
			parts = append(parts, "tab for subagents")
		}
		parts = append(parts, "? for shortcuts")
	default:
		parts = withModel("? for shortcuts")
	}
	sep := " " + g.Sep + " "
	text := arrows(g, strings.Join(parts, sep))
	if shell != "" {
		if text != "" {
			text += sep
		}
		text += shell
	}
	text = term.TruncateWith(text, w-2, g.Ellipsis)
	// The mode in its colour, the shell hint in the shell colour, the
	// rest subtle.
	var b strings.Builder
	rest := text
	if mode != "" && strings.HasPrefix(rest, mode) {
		b.WriteString(th.Render(modeTok, mode))
		rest = rest[len(mode):]
	}
	if shell != "" && strings.HasSuffix(rest, shell) {
		b.WriteString(th.Render(theme.Subtle, strings.TrimSuffix(rest, shell)))
		b.WriteString(th.Render(theme.ShellBorder, shell))
	} else {
		b.WriteString(th.Render(theme.Subtle, rest))
	}
	return "  " + b.String()
}

// stateWord is the state a row names in the directory view, in Claude
// Code's words: a job that waits for its user, one in a turn, one that
// answered and has more to do (under Working, its glyph steady), one
// that is done, stopped or failed. "" for a state Claude Code has no
// word for (a turn the user interrupted).
func stateWord(e *Entry, grp Group, now time.Time) string {
	switch {
	case grp == GroupNeedsYou:
		return "Needs input"
	case e.Status == StatusFailed:
		return "Failed"
	case stopped(e):
		return "Stopped"
	case e.Status == StatusInterrupted:
		return ""
	case grp == GroupRunning && (e.Status == StatusRunning || e.Status == StatusQueued || spinning(e, now)):
		return "Working"
	case grp == GroupRunning:
		return "Idle"
	}
	return "Done"
}

// resumable reports a row whose work ended without finishing: stopped
// or failed. Enter resumes it.
func resumable(e *Entry) bool {
	return e != nil && e.Shell == nil && (stopped(e) || e.Status == StatusFailed)
}

// modeIndicator is the window's permission mode as Claude Code 2.1.341's
// agents view shows it first in the footer: the mode's glyph and short
// name in its colour, without `on` and the cycle hint; nothing in the
// default mode.
func (h *Hub) modeIndicator(env dialogs.Env) (string, theme.Token) {
	g := env.Glyphs
	var glyph, text string
	var tok theme.Token
	switch nonEmpty(h.def.Mode, h.o.Mode) {
	case "auto":
		glyph, text, tok = g.AcceptEdits, "auto mode", theme.ModeAuto
	case "acceptEdits":
		glyph, text, tok = g.AcceptEdits, "accept edits", theme.ModeAcceptEdits
	case "plan":
		glyph, text, tok = g.Pause, "plan mode", theme.ModePlan
	case "bypassPermissions":
		glyph, text, tok = g.AcceptEdits, "bypass permissions", theme.Error
	case "dontAsk":
		glyph, text, tok = g.AcceptEdits, "don't ask", theme.Error
	default:
		return "", tok
	}
	return glyph + " " + text, tok
}

// removable are the sessions of a section that Ctrl+X on its header
// removes: all but the attached one and those still starting.
func (h *Hub) removable(sec string) []string {
	var ids []string
	for _, s := range h.sections() {
		if s.key != sec {
			continue
		}
		for _, e := range s.rows {
			if e.Status != StatusStarting {
				ids = append(ids, e.SessionID)
			}
		}
	}
	return ids
}

// shortcutsView is the `?` grid that replaces the footer (Claude Code
// 2.1.337, bundle `ed`, captures agents-hub-parity/337-cc-help*): three
// rows, filled column by column, each column as wide as its widest hint
// plus four spaces. As there, the hints follow the selected row: rename,
// pin (or unpin) and Ctrl+X (`to stop` while it works, `to remove` once
// it ended) only on a session row, none of them on a group header. The
// keys come from the keymap, so rebindings show.
func (h *Hub) shortcutsView(env dialogs.Env, w int) []string {
	g := env.Glyphs
	open := ""
	n := 0
	for _, r := range h.listRows() {
		if r.kind != rowHeader {
			n++
		}
	}
	switch {
	case n == 1:
		open = "alt+1"
	case n > 1:
		open = "alt+1-" + itoa(min(n, 9))
	}
	// Claude Code 2.1.341 says `esc to quit` also when Esc returns to
	// the session the view was opened from.
	leave := "esc to quit"
	var e *Entry
	if r := h.selRow(); r != nil && r.kind == rowSession && r.e.Status != StatusStarting {
		e = r.e
	}
	var items []string
	add := func(on bool, item string) {
		if on {
			items = append(items, item)
		}
	}
	add(e != nil, keyName(env, ActRename)+" to rename")
	add(true, keyName(env, ActFind)+" to find")
	add(true, "alt+↑/↓ to jump groups")
	add(true, keyName(env, ActGroupBy)+" to switch views")
	add(true, "ctrl+j to add a line")
	add(true, "@ to mention")
	if e != nil {
		pin := " to pin to top"
		if h.pinned(e.SessionID) {
			pin = " to unpin"
		}
		add(true, keyName(env, ActPin)+pin)
	}
	add(open != "", open+" to open")
	if e != nil {
		verb := " to remove"
		if grp := h.groupOf(e); grp == GroupRunning || grp == GroupNeedsYou {
			verb = " to stop"
		}
		add(true, keyName(env, ActStop)+verb)
	}
	add(true, leave)
	add(true, "? to close")
	for i := range items {
		items[i] = arrows(g, items[i])
	}
	rows := 3
	for ; rows < len(items); rows++ {
		if gridWidth(items, rows) <= w-2 {
			break
		}
	}
	out := make([]string, rows)
	for c := 0; c*rows < len(items); c++ {
		col := items[c*rows : min((c+1)*rows, len(items))]
		cw := 0
		for _, it := range col {
			cw = max(cw, term.Width(it))
		}
		for r, it := range col {
			if (c+1)*rows < len(items) {
				it = term.PadRight(it, cw+4)
			}
			out[r] += it
		}
	}
	for i, l := range out {
		out[i] = "  " + env.Theme.Render(theme.Subtle, term.TruncateWith(strings.TrimRight(l, " "), w-2, g.Ellipsis))
	}
	return out
}

// gridWidth is the width of items laid out column by column in rows rows.
func gridWidth(items []string, rows int) int {
	total := 0
	for c := 0; c*rows < len(items); c++ {
		cw := 0
		for _, it := range items[c*rows : min((c+1)*rows, len(items))] {
			cw = max(cw, term.Width(it))
		}
		total += cw + 4
	}
	return total - 4
}

// arrows spells the arrow keys out for ASCII terminals.
func arrows(g *term.GlyphSet, s string) string {
	if !g.ASCII {
		return s
	}
	return strings.NewReplacer("↑/↓", "up/down", "↑", "up", "↓", "down", "→", "right", "←", "left").Replace(s)
}

// peekView is the bordered peek panel (HUB-07).
// peekView draws the peek box in at most maxH rows and returns the reply
// caret in it (py -1: none).
func (h *Hub) peekView(env dialogs.Env, w, maxH int) ([]string, int, int) {
	th, g := env.Theme, env.Glyphs
	e := h.entryOf(h.peekID)
	inner := max(w-4, 10)
	var body, kids []string
	add := func(tok theme.Token, s string) {
		for _, l := range term.Wrap(term.Sanitize(s, term.Prose), inner) {
			body = append(body, th.Render(tok, l))
		}
	}
	if e == nil {
		add(theme.Subtle, "This session is no longer listed.")
	} else {
		grp := groupOf(e)
		if h.jobRow(e) {
			// Claude Code's peek of a job: its row's line (the last
			// output line, `exit 3 — bad`, `stopped`), nothing else.
			if a := h.activityOf(e, grp, "", env.Now); a != "" {
				add(theme.Text, a)
			} else {
				body = append(body, "")
			}
		} else {
			add(theme.TextStrong, h.sessionLabel(e)+" · "+h.activityOf(e, grp, "", env.Now))
		}
		switch {
		case h.jobRow(e):
			// a job has no exchange to show
		case h.peek == nil:
			add(theme.Subtle, "loading…")
		case h.peek.Err != "":
			add(theme.Error, h.peek.Err)
		default:
			body = append(body, h.peekBody(env, e, inner)...)
		}
		if e.Children > 0 {
			kids = h.peekChildren(env, e, inner)
		}
		switch {
		case h.peek != nil && len(h.peek.Queued) > 0:
			// MSG-18: one line per sender, the most waiting first.
			for i, q := range h.peek.Queued {
				if i == 3 {
					rest, n := 0, len(h.peek.Queued)-3
					for _, r := range h.peek.Queued[3:] {
						rest += r.N
					}
					add(theme.Subtle, "queued "+itoa(rest)+" "+g.Sep+" from "+plural(n, "other sender"))
					break
				}
				add(theme.Subtle, "queued "+itoa(q.N)+" "+g.Sep+" from "+q.From)
			}
		case e.QueuedMessages > 0:
			add(theme.Subtle, "queued "+itoa(e.QueuedMessages)+" message(s)")
		}
	}
	if h.result != "" {
		add(theme.Subtle, arrows(env.Glyphs, h.result))
	}
	ph := "reply"
	switch {
	case h.comment:
		ph = "comment for the agent"
	case e != nil && h.jobRow(e):
		// a job takes a reply as its input (HUB-30): Claude Code's `reply`
	case e != nil && groupOf(e) == GroupRunning && turnRuns(e):
		ph = "steer — the agent reads it at its next step"
	case h.peek != nil && len(h.peek.Questions) > 0:
		ph = "type an answer, or pick an option by its number"
	}
	h.rep.SetTheme(th)
	h.rep.SetGlyphs(g)
	h.rep.SetPlaceholder(ph)
	h.repW = max(w-4, 1)
	reply, cx, cy := h.rep.View(h.repW, replyCap(maxH))
	room := maxH - 2
	if h.refused[h.peekID] != "" {
		room-- // the refusal line under the reply
	}
	// The children block gives way first: whole, its count line, or none.
	if free := room - len(body) - 1 - len(reply); free < len(kids) {
		kids = kids[:max(min(free, 1), 0)]
	}
	body = append(append(body, kids...), "")
	// The title and the whole reply stay; the middle gives way.
	keep := max(room-len(reply), 1)
	if len(body) > keep {
		body = append(body[:1], body[len(body)-(keep-1):]...)
	}
	if len(body)+len(reply) > room {
		reply = reply[len(reply)-max(room-len(body), 0):]
		cy = -1
	}
	replyAt := len(body)
	body = append(body, reply...)
	if msg := h.refused[h.peekID]; msg != "" {
		// Claude Code: the refusal stays under the reply (dim).
		body = append(body, th.Render(theme.Subtle, term.Truncate(msg, inner)))
	}
	// Claude Code draws the panel's border dim.
	dim := theme.Spec{Faint: true}.Render
	out := []string{dim(g.RoundTL + strings.Repeat(g.BoxH, w-2) + g.RoundTR)}
	for _, l := range body {
		out = append(out, dim(g.BoxV)+" "+term.PadRight(term.Truncate(l, w-4), w-4)+" "+dim(g.BoxV))
	}
	out = append(out, dim(g.RoundBL+strings.Repeat(g.BoxH, w-2)+g.RoundBR))
	if cy < 0 || len(reply) == 0 {
		return out, 0, -1
	}
	return out, 2 + cx, 1 + replyAt + cy
}

func (h *Hub) peekBody(env dialogs.Env, e *Entry, inner int) []string {
	th := env.Theme
	var out []string
	add := func(tok theme.Token, s string) {
		for _, l := range term.Wrap(term.Sanitize(s, term.Prose), inner) {
			out = append(out, th.Render(tok, l))
		}
	}
	d := h.peek
	if len(d.Approvals) > 0 {
		a := d.Approvals[0]
		head := "approve " + a.Tool + ":"
		if a.Title != "" {
			head = a.Title
		}
		add(theme.Warning, head)
		subj := approvalSubject(a)
		lines := strings.Split(term.Sanitize(subj, term.Subject), "\n")
		for i, l := range lines {
			if i == 8 {
				add(theme.Subtle, "… (attach to see the whole request)")
				break
			}
			out = append(out, "  "+term.Truncate(l, inner-2))
		}
		if a.Risk != "" {
			risk := "risk: " + a.Risk
			if a.Reason != "" {
				risk += " · " + a.Reason
			}
			tok := theme.Subtle
			if a.Risk == state.RiskHigh {
				tok = theme.Error
				risk += " · approving needs a second press"
			}
			add(tok, risk)
		}
		if len(a.Effects) > 0 {
			add(theme.Subtle, "effects: "+strings.Join(a.Effects, ", "))
		}
		wait := ""
		if !a.CreatedAt.IsZero() {
			wait = "waiting " + FormatAge(env.Now.Sub(a.CreatedAt))
		}
		if !a.ExpiresAt.IsZero() && a.ExpiresAt.After(env.Now) {
			wait += " · expires in " + anim.FormatElapsed(a.ExpiresAt.Sub(env.Now).Truncate(time.Second))
		}
		if a.SessionID != "" && a.SessionID != e.SessionID {
			if t := d.ChildTitles[a.SessionID]; t != "" {
				wait += " · from " + t
			} else {
				wait += " · from a subagent"
			}
		}
		if n := h.others(e); n > 0 {
			wait += " · " + plural(n, "other client") + " attached"
		}
		if wait != "" {
			add(theme.Subtle, strings.TrimPrefix(wait, " · "))
		}
		h.grants = env.HasGate("permission_grants")
		var keys []string
		for i, o := range h.peekOptions() {
			k := itoa(i + 1)
			switch {
			case i == 0:
				k = "a"
			case !o.approve:
				k = "r"
			case o.scope == "session":
				k = "s"
			}
			keys = append(keys, k+" "+o.label)
		}
		opts := strings.Join(keys, " · ") + " · c comment"
		if len(d.Approvals) > 1 {
			opts += " · " + itoa(len(d.Approvals)-1) + " more after this"
		}
		add(theme.Subtle, opts)
		return out
	}
	if len(d.Questions) > 0 {
		q := d.Questions[0]
		for qi, qq := range q.Questions() {
			if qq.Header != "" {
				add(theme.Warning, qq.Header)
			}
			add(theme.Text, qq.Question)
			for i, o := range qq.Options {
				line := itoa(i+1) + ". " + o.Label
				if o.Description != "" {
					line += " — " + o.Description
				}
				if qi == 0 && h.qPick == i+1 {
					add(theme.Suggestion, env.Glyphs.Prompt+" "+line)
				} else {
					add(theme.Text, "  "+line)
				}
			}
		}
		if h.firstQuestion() == nil {
			add(theme.Subtle, "several questions or a multiple choice: → to attach and answer")
		}
		return out
	}
	if d.Turn != nil && d.Turn.Status == state.TurnFailed && d.Turn.Error != "" {
		add(theme.Error, "failed: "+d.Turn.Error)
		// HUB-07: the daemon's error code and retryable flag.
		if code := d.Turn.Metadata["error_code"]; code != "" {
			retry := "not retryable"
			if d.Turn.Metadata["error_retryable"] == "true" {
				retry = "retryable"
			}
			add(theme.Subtle, "code "+code+" · "+retry)
		}
	}
	// Last messages, newest last: up to three items.
	var shown []string
	for i := len(d.Items) - 1; i >= 0 && len(shown) < 3; i-- {
		it := d.Items[i]
		switch it.Type {
		case state.ItemAssistant:
			if t := strings.TrimSpace(it.Text()); t != "" {
				shown = append(shown, "● "+firstLines(t, 3))
			}
		case state.ItemUser:
			if t := strings.TrimSpace(it.Text()); t != "" {
				shown = append(shown, "❯ "+firstLines(t, 2))
			}
		case state.ItemToolCall:
			_, name, _ := it.ToolCall()
			shown = append(shown, "● "+name)
		}
	}
	for i := len(shown) - 1; i >= 0; i-- {
		add(theme.Text, shown[i])
	}
	// A shell job has no messages: its line is in the head (Claude Code
	// peeks a shell job as its last line above the reply field).
	if len(shown) == 0 && (d.Turn == nil || d.Turn.Error == "") && e.Shell == nil {
		add(theme.Subtle, "no messages yet")
	}
	if n := len(d.FilesChanged); n > 0 {
		names := strings.Join(d.FilesChanged[:min(n, 3)], ", ")
		if n > 3 {
			names += ", …"
		}
		add(theme.Subtle, "done: "+plural(n, "file")+" changed ("+names+")")
	}
	return out
}

// peekChildren is the parent's children block (HUB-07): `3 running · 1
// needs input · 12 done`, then up to two children, those waiting first.
func (h *Hub) peekChildren(env dialogs.Env, e *Entry, inner int) []string {
	th, g := env.Theme, env.Glyphs
	var out []string
	var tree *state.TreeNode
	if h.peek != nil {
		tree = h.peek.Tree
	}
	if tree == nil {
		kids := itoa(e.ChildrenRunning) + " running"
		if e.ChildrenNeedingInput > 0 {
			kids += " · " + itoa(e.ChildrenNeedingInput) + " need input"
		}
		kids += " · " + itoa(e.Children) + " subagents"
		return []string{th.Render(theme.Subtle, term.Truncate(kids, inner))}
	}
	var all []*state.TreeNode
	var walk func(n *state.TreeNode)
	walk = func(n *state.TreeNode) {
		for i := range n.Children {
			all = append(all, &n.Children[i])
			walk(&n.Children[i])
		}
	}
	walk(tree)
	running, need, done, failed := 0, 0, 0, 0
	for _, c := range all {
		switch {
		case c.PendingApprovals > 0:
			need++
		case c.Status == state.AgentRunning:
			running++
		case c.Status == state.AgentCompleted:
			done++
		case c.Status == state.AgentFailed:
			failed++
		}
	}
	var parts []string
	if running > 0 {
		parts = append(parts, itoa(running)+" running")
	}
	if need > 0 {
		parts = append(parts, itoa(need)+" needs input")
	}
	if done > 0 {
		parts = append(parts, itoa(done)+" done")
	}
	if failed > 0 {
		parts = append(parts, itoa(failed)+" failed")
	}
	if len(parts) == 0 {
		parts = append(parts, plural(len(all), "subagent"))
	}
	out = append(out, th.Render(theme.Subtle, term.Truncate(strings.Join(parts, " "+g.Sep+" "), inner)))
	rank := func(c *state.TreeNode) int {
		switch {
		case c.PendingApprovals > 0:
			return 0
		case c.Status == state.AgentRunning:
			return 1
		}
		return 2
	}
	sort.SliceStable(all, func(i, j int) bool {
		if rank(all[i]) != rank(all[j]) {
			return rank(all[i]) < rank(all[j])
		}
		return all[i].UpdatedAt.After(all[j].UpdatedAt)
	})
	for _, c := range all[:min(len(all), 2)] {
		ce := &Entry{SessionID: c.SessionID, Status: treeStatus(c), PendingApprovals: c.PendingApprovals, Activity: c.Activity}
		glyph, tok := rowGlyph(ce, groupOf(ce), g, anim.MotionReduced, env.Now, false, false)
		title := nonEmpty(c.Description, nonEmpty(c.Name, c.SessionID))
		if c.SubagentType != "" {
			title = c.SubagentType + ": " + title
		}
		line := "  " + th.Render(tok, glyph) + " " + th.Render(theme.Text, term.Sanitize(title, term.Inline))
		if act := activityText(ce, groupOf(ce)); act != "" {
			line += th.Render(theme.Subtle, " · "+term.Sanitize(act, term.Inline))
		}
		out = append(out, term.TruncateWith(line, inner, g.Ellipsis))
	}
	return out
}

// approvalSubject is the text a human approves.
func approvalSubject(a state.Approval) string {
	var in struct {
		Command string `json:"command"`
		Path    string `json:"path"`
	}
	_ = json.Unmarshal(a.Input, &in)
	switch {
	case in.Command != "":
		return in.Command
	case in.Path != "":
		return in.Path
	case a.Summary != "":
		return a.Summary
	case a.Resource != "":
		return a.Resource
	}
	return a.Tool
}

func firstLines(s string, n int) string {
	ls := strings.Split(s, "\n")
	if len(ls) > n {
		ls = append(ls[:n], "…")
	}
	return strings.Join(ls, " ")
}

func nonEmpty(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

// ---- /new: the defaults form (HUB-10) ----

// newForm edits every default of the next sessions at once.
type newForm struct {
	field int // 0 model, 1 effort, 2 mode, 3 isolation, 4 workspace, 5 title, 6 run
	model *composer.Model
	title *composer.Model
	vals  [formFields]int // choice index of the choice fields
}

// formFields counts the form's fields; formTitle and formRun are the
// two after the workspace (SESS-04: the next session's title and
// whether it opens or stays in the background).
const (
	formFields = 7
	formTitle  = 5
	formRun    = 6
)

var (
	formEfforts  = []string{"auto", "low", "medium", "high", "xhigh", "max"}
	formModes    = []string{"default", "acceptEdits", "plan", "bypassPermissions", "dontAsk"}
	formIsolates = []string{"shared", "worktree", "ask"}
	formRuns     = []string{"background", "foreground"}
	formLabels   = []string{"Model", "Effort", "Permission mode", "Isolation", "Workspace", "Title", "Run"}
)

func indexOf(list []string, v string) int {
	for i, x := range list {
		if x == v {
			return i
		}
	}
	return 0
}

// openForm opens the /new form on the current defaults.
func (h *Hub) openForm() {
	f := &newForm{model: newInput(), title: newInput()}
	f.model.SetValue(h.def.Model)
	f.title.SetValue(h.def.Title)
	// Unset defaults show what a new session gets from the settings
	// (the effort and the permission mode the hub was opened with).
	f.vals[1] = indexOf(formEfforts, nonEmpty(h.def.Effort, nonEmpty(h.o.Effort, "auto")))
	f.vals[2] = indexOf(formModes, nonEmpty(h.def.Mode, nonEmpty(h.o.Mode, "default")))
	if h.def.Foreground {
		f.vals[formRun] = 1
	}
	f.vals[3] = indexOf(formIsolates, h.isolate())
	f.vals[4] = indexOf(h.workspaces(), nonEmpty(h.def.Workspace, filepath.Clean(nonEmpty(h.o.Workspace, "."))))
	h.form, h.mode = f, "form"
	h.unsay()
}

// choices lists a field's values.
func (h *Hub) choices(field int) []string {
	switch field {
	case 1:
		return formEfforts
	case 2:
		return formModes
	case 3:
		if !h.o.CanWorktree {
			return formIsolates[:1]
		}
		return formIsolates
	case 4:
		return h.workspaces()
	case formRun:
		return formRuns
	}
	return nil
}

// formAction handles a key in the form: ↑/↓ pick a field, ←/→ or Space
// change a choice, typing edits the model, Enter saves, Esc cancels.
func (h *Hub) formAction(a keymap.Action, key string, msg *tea.KeyPressMsg) tea.Cmd {
	f := h.form
	switch {
	case a == ActBack && key != "left", a == keymap.AppEscape, key == "esc":
		h.form, h.mode = nil, ""
		h.say("the defaults are unchanged")
		return nil
	case a == ActOpen || a == ActDispOpen || key == "enter":
		h.def.Model = strings.TrimSpace(f.model.Value())
		h.def.Effort = formEfforts[f.vals[1]]
		if h.def.Effort == nonEmpty(h.o.Effort, "auto") {
			h.def.Effort = ""
		}
		h.def.Mode = formModes[f.vals[2]]
		if h.def.Mode == nonEmpty(h.o.Mode, "default") {
			h.def.Mode = ""
		}
		h.def.Title = strings.TrimSpace(f.title.Value())
		h.def.Foreground = f.vals[formRun] == 1
		h.def.Isolate = h.choices(3)[min(f.vals[3], len(h.choices(3))-1)]
		h.def.Workspace = ""
		if ws := h.choices(4); len(ws) > 0 && ws[f.vals[4]] != filepath.Clean(nonEmpty(h.o.Workspace, ".")) {
			h.def.Workspace = ws[f.vals[4]]
		}
		h.form, h.mode = nil, ""
		h.say("next sessions: " + h.defaultsText(" · "))
		return nil
	case key == "up" || key == "shift+tab":
		f.field = (f.field + formFields - 1) % formFields
		return nil
	case key == "down" || key == "tab":
		f.field = (f.field + 1) % formFields
		return nil
	}
	if in := f.input(); in != nil {
		if t := printableKey(key); t != "" && len([]rune(key)) == 1 || key == "space" {
			in.InsertText(t)
			return nil
		}
		switch {
		case msg != nil:
			in.HandleKey(*msg)
		case key == "left" || key == "right" || key == "home" || key == "end":
			in.HandleKey(keyPress(key))
		}
		in.CloseMenu()
		return nil
	}
	n := len(h.choices(f.field))
	if n == 0 {
		return nil
	}
	switch key {
	case "right", "space", "l":
		f.vals[f.field] = (f.vals[f.field] + 1) % n
	case "left", "h":
		f.vals[f.field] = (f.vals[f.field] + n - 1) % n
	}
	return nil
}

// input is the text field under the cursor (nil on a choice field).
func (f *newForm) input() *composer.Model {
	switch f.field {
	case 0:
		return f.model
	case formTitle:
		return f.title
	}
	return nil
}

// formView draws the form in place of the list; x, y is the model
// field's caret (y -1 when another field is focused).
func (h *Hub) formView(env dialogs.Env, w, room int) ([]string, int, int) {
	th, g := env.Theme, env.Glyphs
	f := h.form
	out := []string{"  " + th.Render(theme.TextStrong, "Defaults of the next sessions") + th.Render(theme.Subtle, "  the open session is unchanged"), ""}
	cx, cy := 0, -1
	for i, label := range formLabels {
		marker := "  "
		if i == f.field {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		head := marker + term.PadRight(label, 16)
		var val string
		if i == 0 || i == formTitle {
			in, hint := f.model, nonEmpty(h.o.Model, "default model")
			if i == formTitle {
				in, hint = f.title, "named after the task"
			}
			in.SetTheme(th)
			in.SetGlyphs(g)
			in.SetPlaceholder(hint)
			in.SetDrawCaret(i == f.field) // the focused field's caret only
			lines, x, _ := in.View(max(w-term.Width(head)-2, 8), 1)
			if len(lines) > 0 {
				val = lines[0]
			}
			if i == f.field {
				cx, cy = term.Width(head)+x, len(out)
			}
		} else {
			cs := h.choices(i)
			v := "-"
			if len(cs) > 0 {
				v = cs[min(f.vals[i], len(cs)-1)]
			}
			if i == 4 {
				v = term.ElidePath(v, max(w-term.Width(head)-8, 10))
			}
			if i == f.field && len(cs) > 1 {
				val = th.Render(theme.Subtle, "◂ ") + th.Render(theme.Text, v) + th.Render(theme.Subtle, " ▸")
				if g.ASCII {
					val = th.Render(theme.Subtle, "< ") + th.Render(theme.Text, v) + th.Render(theme.Subtle, " >")
				}
			} else {
				val = th.Render(theme.Text, v)
			}
		}
		out = append(out, term.Truncate(head+val, w))
	}
	if !h.o.CanWorktree {
		out = append(out, "", "  "+th.Render(theme.Subtle, "worktree isolation needs daemon support (session.create_worktree)"))
	}
	if len(out) > room {
		out = out[:room]
	}
	return out, cx, cy
}
