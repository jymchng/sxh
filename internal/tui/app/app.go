// Package app is sxh-tui's root bubbletea model: it routes daemon events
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
//     RegisterLiveRows, RegisterStatusValue (hooks.go).
package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Options configure the root model.
type Options struct {
	Link     daemonlink.Link
	Caps     daemonlink.Capabilities
	Role     daemonlink.Role
	Snapshot state.Snapshot // attached session, loaded before the program starts

	Term        term.Caps
	Theme       *theme.Theme
	Keys        *keymap.Keymap
	Motion      anim.Motion
	Clock       anim.Clock
	Header      transcript.Header
	HistoryPath string
	Workspace   string
	Version     string
	Socket      string
	PlainVerbs  bool
	Clock24     bool
	// Title sets the terminal window title from the session name.
	Title bool
	// ConfigDir is the sxh config directory holding tui.json, themes/ and
	// keybindings.json ("" = settings cannot be saved).
	ConfigDir string
	// Ctx bounds RPCs (cancelled on exit).
	Ctx context.Context
	// Inbox forwards external messages (signals) into the program.
	Inbox <-chan tea.Msg

	// KeysPath is keybindings.json (hot reload, /keybindings; "" disables
	// both) and KeyDiagnostics the problems found loading it.
	KeysPath       string
	KeyDiagnostics []keymap.Diagnostic
	// ConfigPath is tui.json (/vim stores editorMode there).
	ConfigPath string
	// EditorMode "vim" starts the composer in vim mode; VimRemaps maps
	// two-key INSERT sequences to keys (for example "jj": "esc").
	EditorMode string
	VimRemaps  map[string]string
	// Prompt is submitted once the session is connected (`sxh-tui
	// "<prompt>"`, LAUNCH-01). It waits in the local queue, which the
	// first connection drains.
	Prompt string
	// AllowBypass adds bypassPermissions to the Shift+Tab cycle
	// (--dangerously-skip-permissions; the daemon still decides, D5).
	AllowBypass bool
	// Notify configures the alert when a request waits for a human
	// (D14: off by default).
	Notify NotifyOptions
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

	tr      *transcript.Model
	comp    *composer.Model
	dlg     dialogs.Stack
	toasts  statusline.Toasts
	verbose bool // ctrl+o detailed transcript

	// double-press windows (800 ms)
	ctrlCAt, ctrlDAt, escAt time.Time

	// local queue: prompts submitted while a turn runs, when the daemon
	// has no turn queue (D9 fallback).
	queue   []string
	pending *inflight

	// clock offset: min(receive − occurred_at) over recent live events.
	skew      time.Duration
	skewKnown bool

	// feat holds feature-file state (feature[T]); initCmds run from Init.
	feat     map[string]any
	initCmds []tea.Cmd

	exit    ExitInfo
	quiting bool
	// restream restarts the event stream for another session (/clear).
	restream func(sessionID string, cursor int64)

	// cfg is the client settings state (cmd_config.go, cmd_statusline.go).
	cfg tuiSettings
}

// ExitInfo is returned to cmd/sxh-tui after the program ends.
type ExitInfo struct {
	SessionID string
	Name      string
	Active    bool // a turn was active or queued at exit
	Err       error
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
		clock: o.Clock, tr: newTranscript(), w: 80, h: 24,
	}
	m.now = m.clock.Now()
	ch := m.s.Load(o.Snapshot)
	m.s.SetConn(state.Conn{State: state.ConnConnecting})
	m.comp = composer.New(composer.Options{
		Glyphs: m.g, Theme: m.th, HistoryPath: o.HistoryPath, Workspace: o.Workspace,
		SessionID: m.s.ID(), Commands: m.menuItems, Now: m.clock.Now,
	})
	if !o.Role.CanSubmit() {
		m.comp.SetDisabled("attached as " + string(o.Role) + " · read only")
	}
	m.tr.Sync(m.s, ch)
	m.openPendingApprovals()
	m.runSetupHooks()
	if p := strings.TrimSpace(o.Prompt); p != "" && o.Role.CanSubmit() {
		m.queue = append(m.queue, p)
		_ = m.comp.History().Append(historyEntry(m, p))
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
	return info
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(append(m.initCmds, m.arm(), m.attached())...)
}

// AttachHook runs when a session is attached (program start, /clear,
// resume, fork): features fetch their initial daemon data here.
type AttachHook func(m *Model) tea.Cmd

var attachHooks []AttachHook

// RegisterAttachHook adds an AttachHook. Call from init().
func RegisterAttachHook(h AttachHook) { attachHooks = append(attachHooks, h) }

func (m *Model) attached() tea.Cmd {
	var cmds []tea.Cmd
	for _, h := range attachHooks {
		cmds = append(cmds, h(m))
	}
	return tea.Batch(cmds...)
}

// gate reports a daemon feature gate.
func (m *Model) gate(name string) bool { return m.o.Caps.Gate(daemonlink.Gate(name)) }

// menuItems feeds the composer's slash menu from the command registry.
func (m *Model) menuItems() []composer.MenuItem {
	var out []composer.MenuItem
	for _, e := range commands.Entries(m.gate) {
		out = append(out, composer.MenuItem{
			Name: e.Name, Aliases: e.Aliases, ArgHint: e.ArgHint,
			Description: e.Description, Unavailable: e.Unavailable,
		})
	}
	return out
}

// env is the dialog environment.
func (m *Model) env() dialogs.Env {
	return dialogs.Env{Theme: m.th, Glyphs: m.g, Keys: m.keys, Now: m.now, Session: m.s, Gate: m.gate}
}

// Push opens a dialog.
func (m *Model) Push(d dialogs.Dialog) tea.Cmd {
	m.dlg.Push(d)
	m.comp.CloseMenu()
	return m.arm()
}

// Run builds the program, starts the event stream and blocks until exit.
func Run(ctx context.Context, o Options, popts ...tea.ProgramOption) (ExitInfo, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	o.Ctx = ctx
	m := New(o)
	p := tea.NewProgram(m, popts...)
	var stop context.CancelFunc
	m.restream = func(sid string, cursor int64) {
		if stop != nil {
			stop()
		}
		sctx, c := context.WithCancel(ctx)
		stop = c
		term.Go(func(pm term.PanicMsg) { p.Send(pm) }, func() {
			_ = o.Link.Stream(sctx, sid, cursor, p)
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
				p.Send(msg)
			}
		}
	}()
	_, err := p.Run()
	cancel()
	_ = m.comp.SaveDraft() // the draft and stash survive a restart
	info := m.Exit()
	dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer dcancel()
	_ = o.Link.Detach(dctx, info.SessionID)
	return info, err
}

func newTranscript() *transcript.Model { return transcript.New() }
