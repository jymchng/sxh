// Package app is sxh's root bubbletea model: it routes daemon events
// into the state mirror, keys through the keymap to the focused component,
// component intents to daemonlink RPCs, and composes the regions of the
// screen (design §2.1, §7.3).
//
// Extension seams:
//   - slash commands: one file per command, commands.Register in init()
//     (see cmd_*.go);
//   - dialogs: implement dialogs.Dialog and push it with Model.Push (or
//     Host.Push from a command);
//   - key actions: keymap.RegisterAction/RegisterBinding, then handle the
//     action in an ActionHandler registered with RegisterActionHandler;
//   - event reducers: state.Register; transcript renderers:
//     transcript.RegisterItemRenderer / RegisterTool; footer segments:
//     statusline.RegisterSegment;
//   - feature wiring without core edits: RegisterSetupHook,
//     RegisterUpdateHook, RegisterKeyHook, RegisterSubmitHook,
//     RegisterLiveRows, RegisterStatusValue, RegisterAttachHook,
//     RegisterDeadlineHook, RegisterFrameHook, RegisterChangeHook,
//     RegisterBelowFooter (hooks.go); full-screen dialogs use
//     dialogs.Screen placement.
package app

import (
	"context"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"io"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// WorktreeInfo describes the worktree of a -w session (Claude Code's
// status line worktree object).
type WorktreeInfo struct {
	Name, Path, Branch, OriginalCwd, OriginalBranch string
}

// Options configure the root model.
type Options struct {
	// ModeFromFlag: the launch named the permission mode
	// (--permission-mode), so the session's mode is not the default.
	ModeFromFlag bool
	// SafeMode: a safe-mode session (--safe-mode): only a managed
	// status line shows, and /statusline, /theme and /keybindings say
	// what is off.
	SafeMode bool
	// SafeModeExit says how to leave safe mode, lower case ("restart
	// without --safe-mode", "unset SXH_SAFE_MODE"); the safe-mode texts
	// of /theme and /keybindings end with it.
	SafeModeExit string
	// Worktree is the git worktree -w made for this session (its Path
	// empty otherwise): the status line's worktree object.
	Worktree *WorktreeInfo
	// Linear: the command runs for linear mode (RunPrintCommand from
	// cmd/sxh's linear driver): the session stays open after it, so a
	// forked skill runs in the background as in the terminal UI instead
	// of being waited for.
	Linear bool

	// PrintMode: the model runs one slash command without a terminal
	// (RunPrintCommand, `sxh -p "/name"`).
	PrintMode bool
	Link      daemonlink.Link
	Caps      daemonlink.Capabilities
	Role      daemonlink.Role
	Snapshot  state.Snapshot // attached session, loaded before the program starts

	Term        term.Caps
	Theme       *theme.Theme
	Keys        *keymap.Keymap
	Motion      anim.Motion
	Clock       anim.Clock
	Header      transcript.Header
	HistoryPath string
	// NoHistory: the prompts are not recorded (Claude Code's
	// CLAUDE_CODE_SKIP_PROMPT_HISTORY).
	NoHistory bool
	// Unsaved warns, above the mode line, that the session is not saved.
	Unsaved    string
	Workspace  string
	Version    string
	Socket     string
	PlainVerbs bool
	// SpinnerVerbs is Claude Code's spinnerVerbs {mode, verbs}; it wins
	// over sxhTui.spinnerVerbs.
	SpinnerVerbs anim.VerbSet
	TimeFormat   anim.TimeFormat
	// Title sets the terminal window title from the session name.
	Title bool
	// ConfigDir is the sxh config directory holding themes/ and
	// keybindings.json ("" = unknown).
	ConfigDir string
	// Ctx bounds RPCs (cancelled on exit).
	Ctx context.Context
	// LaunchEnviron is the launcher's environment, passed as the launch
	// environment of the sessions this TUI creates itself (hub dispatch,
	// /clear; SHELL-1). nil sends none (--no-shell-env, role below
	// approver).
	LaunchEnviron []string
	// StartAs makes the new session sid run as the agent of that name,
	// as the launcher's `--agent <name>` does for the session it
	// starts: the launcher gives its own code for it, so that a task
	// "@name ..." typed in the agents view gets what `sxh --agent name`
	// gets and nothing else. It removes the session when it fails. nil:
	// such a task is sent with its mention as text.
	StartAs func(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid, agent string) error
	// Hub opens the agent hub as the first screen (sxh agents).
	Hub bool
	// Resumed: the launch continued an existing session (-c, -r); a
	// long, idle one asks "Resume this conversation?" first (SESS-17).
	Resumed bool
	// HubHolder is the session created only to hold that hub (plain `sxh
	// agents`, HUB-27): hubs never list it, as Claude Code's agents view
	// has no session of its own; RemoveHubHolder deletes it at exit.
	HubHolder string
	// HubModeGiven: the launch named a permission mode (`sxh agents
	// --permission-mode plan`). A plain `sxh agents` shows none in its
	// footer, as Claude Code 2.1.358's (live).
	HubModeGiven bool
	// HubOverview is the session.overview the launch asked for before
	// the screen started (`sxh agents`): the root hub's first rows.
	HubOverview *HubOverview
	// Inbox forwards external messages (signals) into the program.
	Inbox <-chan tea.Msg

	// KeysPath is keybindings.json (hot reload, /keybindings; "" disables
	// both) and KeyDiagnostics the problems found loading it.
	KeysPath       string
	KeyDiagnostics []keymap.Diagnostic
	// Prefs reads and writes the client's preferences (nil: changes
	// apply to this session only); PrefValues is the snapshot read at
	// start.
	Prefs      *prefs.Store
	PrefValues *prefs.Values
	// PrefsFresh says PrefValues was read with this session attached,
	// right before the program starts: the attach does not read the
	// preferences again.
	PrefsFresh bool
	// EditorMode "vim" starts the composer in vim mode; VimRemaps maps
	// two-key INSERT sequences to keys (for example "jj": "esc").
	EditorMode string
	VimRemaps  map[string]string
	// BypassInCycle puts bypassPermissions in the Shift+Tab cycle. sxh
	// sets it for every launch (owner decision 2026-12-08, a deviation
	// from Claude Code, which offers it only after
	// --dangerously-skip-permissions, --allow-dangerously-skip-permissions
	// or --permission-mode bypassPermissions).
	BypassInCycle bool
	// Prompt is submitted once the session is connected (`sxh
	// "<prompt>"`, LAUNCH-01). It waits in the local queue, which the
	// first connection drains.
	Prompt string
	// Prefill is put in the prompt box without being submitted (Claude
	// Code's --prefill).
	Prefill string
	// Notify configures the alert when a request waits for a human
	// (D14: off by default).
	Notify NotifyOptions

	// Terminal integration (terminal.go, TUI-6).
	TurnNotify   term.NotifyChannel // TERM-16: turn finished while unfocused, off by default (D14)
	Progress     bool               // OSC 9;4 while a turn runs (TERM-15)
	CopyOnSelect bool               // copy a mouse selection on release (TERM-07)
	NoSyntax     bool               // code highlighting off
	// SyntaxEnv is the environment setting that turned code highlighting
	// off ("CLAUDE_CODE_SYNTAX_HIGHLIGHT=0", "" = none): the theme
	// picker names it and Ctrl+T does nothing, as in Claude Code.
	SyntaxEnv   string
	FocusView   bool                         // start in the /focus view (TERM-10)
	ReloadTheme func() (*theme.Theme, error) // re-read on focus (nil: no hot reload)
	Warnings    []string                     // start-up hints (tmux), shown as toasts
	// FormerFiles are notes about files of older sxh versions that are
	// still in place and not read (tui.json, config.json); /doctor
	// lists them.
	FormerFiles []string
	// AutoUpdate is one check of the auto-updater (cli.AutoUpdate; nil:
	// none): run at start and every 30 minutes until an update is
	// installed (autoupdate.go, OWN-101).
	AutoUpdate func(ctx context.Context) UpdateResult
}

// Model is the root tea.Model.
type Model struct {
	o      Options
	ctx    context.Context
	s      *state.Session
	keys   *keymap.Keymap
	th     *theme.Theme
	g      *term.GlyphSet
	clock  anim.Clock
	w, h   int
	now    time.Time
	ticker anim.Ticker
	// frame: the last frame View drew, while no Update changed the
	// model (frame.go, PERF-TUI-14).
	frame frameCache

	tr *transcript.Model
	// autoRows: which "Allowed by auto mode" rows show (never nil after New).
	autoRows *transcript.AutoRows
	// autoToasts counts the auto mode notifications that fold
	// (cmd_automode.go).
	autoToasts *autoToasts
	afterCard  *afterCardState // aftercard.go
	comp       *composer.Model
	dlg        dialogs.Stack
	toasts     statusline.Toasts
	verbose    bool // ctrl+o detailed transcript
	// prefs is the snapshot of the client's preferences (prefs.go); never
	// nil.
	prefs *prefs.Values

	// double-press windows (800 ms)
	ctrlCAt, ctrlDAt, escAt time.Time

	// local queue: prompts submitted while a turn runs, when the daemon
	// has no turn queue (D9 fallback).
	queue []localInput
	// pasted maps a prompt's text to its parts while it waits to be
	// sent: turn.submit then gets each paste between Claude Code's
	// <pasted_content> tags (doSubmit).
	pasted  map[string][]ccprompt.PasteSegment
	pending *inflight

	// clock offset: min(receive − occurred_at) over recent live events.
	skew      time.Duration
	skewKnown bool

	// feat holds feature-file state (feature[T]); initCmds run from Init.
	feat map[string]any
	// histSteps counts consecutive steps back in the prompt history
	// (keys.go historyHint).
	histSteps int
	initCmds  []tea.Cmd

	exit    ExitInfo
	quiting bool
	// restream restarts the event stream for another session (/clear).
	restream func(sessionID string, cursor int64)

	// cfg is the client settings state (cmd_config.go, cmd_statusline.go).
	cfg tuiSettings

	// ti is the terminal integration, mouse and transcript-mode state
	// (terminal.go, mouse.go, tmode.go).
	ti termState
}

// ExitInfo is returned to cmd/sxh after the program ends.
type ExitInfo struct {
	SessionID string
	Name      string
	Active    bool // a turn was active or queued at exit
	// Background work that keeps running in sxh-daemon (LAUNCH-14).
	Shells, Monitors, Agents, Workflows int

	Err error
	// Backgrounded: /background sent the session to the background; the
	// launcher prints Claude Code's "backgrounded · <short>" block in
	// place of the resume line.
	Backgrounded bool
	// Removed: the user removed the session from the agents view (Ctrl+X
	// twice on it) and left with Esc: the launcher prints Claude Code's
	// `Your session moved to the background. Resume it with: …`.
	// NoResume: sxh was left from the agents view, where Claude Code
	// prints no resume line.
	Removed, NoResume bool
}

// doublePress is the window for Ctrl+C / Ctrl+D / Esc double presses.
const doublePress = 800 * time.Millisecond

// New builds the root model from an attached snapshot.
func New(o Options) *Model {
	if o.Clock == nil {
		o.Clock = anim.RealClock{}
	}
	if o.Theme == nil {
		o.Theme = theme.Default()
	}
	if o.Keys == nil {
		o.Keys = keymap.Default()
	}
	if o.Term.Glyphs == nil {
		o.Term.Glyphs = term.Unicode
	}
	if o.Ctx == nil {
		o.Ctx = context.Background()
	}
	m := &Model{
		o: o, ctx: o.Ctx, s: state.New(), keys: o.Keys, th: o.Theme, g: o.Term.Glyphs,
		clock: o.Clock, tr: newTranscript(), autoRows: transcript.NewAutoRows(), w: 80, h: 24,
	}
	m.now = m.clock.Now()
	m.prefs = o.PrefValues
	if m.prefs == nil {
		m.prefs = &prefs.Values{}
	}
	ch := m.s.Load(o.Snapshot)
	m.s.SetConn(state.Conn{State: state.ConnConnecting})
	m.comp = composer.New(composer.Options{
		Glyphs: m.g, Theme: m.th, HistoryPath: o.HistoryPath, NoHistory: o.NoHistory, Workspace: o.Workspace,
		SessionID: m.s.ID(), Commands: m.menuItems, Now: m.clock.Now,
		IsCommand: func(n string) bool { _, ok := commands.Lookup(n); return ok },
	})
	if !o.Role.CanSubmit() {
		m.comp.SetDisabled("attached as " + string(o.Role) + " · read only")
	}
	m.tr.Sync(m.s, ch)
	m.openPendingApprovals()
	m.ti.focusView = o.FocusView
	m.runSetupHooks()
	if p := strings.TrimSpace(o.Prompt); p != "" && o.Role.CanSubmit() {
		m.queue = append(m.queue, promptInput(p))
		_ = m.comp.History().Append(historyEntry(m, p))
	}
	if o.Prefill != "" && o.Role.CanSubmit() {
		m.comp.SetValue(o.Prefill)
	}
	return m
}

// Session exposes the mirror (tests, linear driver).
func (m *Model) Session() *state.Session { return m.s }

// Exit returns the exit information (after the program ends).
func (m *Model) Exit() ExitInfo {
	info := m.exit
	info.SessionID = m.s.ID()
	info.Name = m.s.Info().Name
	info.Active = m.s.ActiveTurn() != nil || len(m.s.QueuedTurns()) > 0 || len(m.queue) > 0
	if hubUI(m).ended == info.SessionID {
		info.SessionID = "" // ended on the way out of the hub: nothing to resume
	}
	b := m.s.Background()
	info.Shells, info.Monitors = b.RunningShells(), b.ActiveMonitors()
	for _, a := range m.s.Agents().All() {
		if a.Live() {
			info.Agents++
		}
	}
	info.Workflows = m.s.RunningWorkflows()
	return info
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	if m.o.Resumed && m.o.Prompt == "" {
		m.resumeSizePending()
	}
	return tea.Batch(append(m.initCmds, m.arm(), m.runAttachHooks(), m.sessionStartHooks(nil))...)
}

// gate reports a daemon feature gate.
func (m *Model) gate(name string) bool {
	if fn, ok := clientGates[name]; ok {
		return fn(m)
	}
	return m.o.Caps.Gate(daemonlink.Gate(name))
}

// clientGates are gates on this client's state rather than the daemon's
// features (for ? panel hints): "tui:mouse_capture".
var clientGates = map[string]func(m *Model) bool{}

// menuItems feeds the composer's slash menu from the command registry.
func (m *Model) menuItems() []composer.MenuItem {
	var out []composer.MenuItem
	// Claude Code's command table order: the "/" menu's ties keep it.
	es := m.commandEntries()
	commands.MenuOrder(es)
	for _, e := range es {
		out = append(out, composer.MenuItem{
			Name: e.Name, Aliases: e.Aliases, ArgHint: e.ArgHint,
			Description: e.Description, Unavailable: e.Unavailable,
			Prompt: e.Prompt,
		})
	}
	return out
}

// env is the dialog environment.
func (m *Model) env() dialogs.Env {
	return dialogs.Env{Theme: m.th, Glyphs: m.g, Keys: m.keys, Now: m.now, Session: m.s, Gate: m.gate, Clock: m.o.TimeFormat, Hyperlinks: m.o.Term.Hyperlinks, Rows: m.h, ShiftEnter: m.shiftEnterNative()}
}

// shiftEnterTerminals send Shift+Enter by themselves, as Claude Code
// 2.1.358's shortcuts have it (live; Windows Terminal, native for
// /terminal-setup, keeps the backslash hint).
var shiftEnterTerminals = map[string]bool{"ghostty": true, "kitty": true, "iTerm.app": true, "WezTerm": true, "WarpTerminal": true}

type shiftEnterUI struct {
	known, native bool
}

// shiftEnterNative reports a terminal of shiftEnterTerminals (looked up
// once).
func (m *Model) shiftEnterNative() bool {
	st := feature[shiftEnterUI](m, "shift_enter")
	if !st.known {
		st.known = true
		st.native = shiftEnterTerminals[detectTerminal(func(k string) string { v, _ := m.getenv(k); return v })]
	}
	return st.native
}

// Push opens a dialog.
func (m *Model) Push(d dialogs.Dialog) tea.Cmd {
	m.dlg.Push(d)
	m.comp.CloseMenu()
	return m.arm()
}

// PaintFPS caps content paints (ARCH-10, design §1.4.6): deltas applied
// within one 33 ms frame reach the terminal in one paint. Key echo is
// painted on the next frame.
const PaintFPS = 30

// Run builds the program, starts the event stream and blocks until exit.
// popts come after the paint cap, so a caller can override it.
func Run(ctx context.Context, o Options, popts ...tea.ProgramOption) (ExitInfo, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	o.Ctx = ctx
	m := New(o)
	base := []tea.ProgramOption{tea.WithFPS(PaintFPS)}
	if !m.syncOutputAllowed() {
		base = append(base, tea.WithFilter(dropSyncOutputReport))
	}
	hc := hiddenCursor(o) // the composer draws the caret (caret_cursor.go)
	if hc != nil {
		base = append(base, tea.WithOutput(hc))
	}
	// The application's messages go through the loop's mailbox; the
	// terminal's go straight to Update (uiloop.go).
	loop := newUILoop(m, programDone(ctx))
	p := tea.NewProgram(loop, append(base, popts...)...)
	loop.send = p.Send
	// Diff hunks are highlighted off the render path; a finished batch
	// redraws the frame (REND-04).
	transcript.SetHighlightNotify(func() { p.Send(transcript.HighlightReadyMsg{}) })
	defer transcript.SetHighlightNotify(nil)
	richUI(m).out, richUI(m).notify = hc, func() { p.Send(thumbReadyMsg{}) }
	var stop context.CancelFunc
	m.restream = func(sid string, cursor int64) {
		if stop != nil {
			stop()
		}
		sctx, c := context.WithCancel(ctx)
		stop = c
		term.Go(func(pm term.PanicMsg) { p.Send(pm) }, func() {
			_ = o.Link.Stream(sctx, sid, cursor, loop)
		})
	}
	m.restream(m.s.ID(), m.s.Cursor())
	go func() {
		for {
			select {
			case <-ctx.Done():
				p.Quit()
				return
			case msg, ok := <-o.Inbox:
				if !ok {
					return
				}
				loop.Send(msg)
			}
		}
	}()
	err := withSavedTitle(titleOut, o.Title && !o.Term.Linear, func() error {
		_, err := p.Run()
		hc.restore(titleOut)
		if !o.Term.Linear {
			_, _ = io.WriteString(titleOut, "\x1b[?2031l")
		}
		return err
	})
	cancel()
	_ = m.comp.SaveDraft() // the draft and stash survive a restart
	info := m.Exit()
	dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer dcancel()
	_ = o.Link.Detach(daemonlink.ExitReason(dctx, "prompt_input_exit"), info.SessionID)
	return info, err
}

func newTranscript() *transcript.Model { return transcript.New() }

func newAutoRows() *transcript.AutoRows { return transcript.NewAutoRows() }

// titleOut is where the program paints (bubbletea's default output).
var titleOut io.Writer = os.Stdout

// withSavedTitle runs fn between a push and a pop of the terminal's title
// stack when sxh sets the title (TERM-14): the title the user had is back
// after exit instead of cleared.
func withSavedTitle(w io.Writer, enabled bool, fn func() error) error {
	if !enabled {
		return fn()
	}
	_, _ = io.WriteString(w, term.PushTitle)
	defer func() { _, _ = io.WriteString(w, term.PopTitle) }()
	return fn()
}
