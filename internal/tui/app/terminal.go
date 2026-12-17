package app

import (
	"os"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Terminal integration (design §1.4.7, §4.1; TERM-13..22): focus
// reporting and the blur freeze, keyboard-protocol and synchronized
// output detection, the window title badge, OSC 9;4 progress,
// notifications, per-session scroll memory and theme hot reload.

// A hook's terminalSequence (05:92; Claude Code: "A terminal escape
// sequence (e.g. OSC 9 / OSC 777 desktop-notification) for Claude Code
// to emit on your behalf"): sxh-daemon has no terminal, so it sends the
// checked sequence in the ephemeral event hook.terminal_sequence
// {sequence, event, turn_id?} and the TUI, which owns the terminal,
// writes it (term.HookSequence checks it again).
func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != eventHookTerminalSequence {
			return nil
		}
		var p struct {
			Sequence string `json:"sequence"`
		}
		if ev.Decode(&p) != nil {
			return nil
		}
		seq := term.HookSequence(p.Sequence, m.o.Term.InTmux)
		if seq == "" {
			return nil
		}
		return tea.Raw(seq)
	})
}

// eventHookTerminalSequence is the daemon's event for a hook's
// terminalSequence (docs/protocol/extensions.md).
const eventHookTerminalSequence = "hook.terminal_sequence"

// blurFreeze is how long animations keep running after the terminal loses
// focus (design §4.1).
const blurFreeze = 2 * time.Second

// termState is the terminal integration state of the root model.
type termState struct {
	// tail drops the pieces of a mouse report split on a slow link
	// (mousetail.go, D348-23).
	tail    mouseTail
	blurred bool
	blurAt  time.Time

	// Keyboard protocol (kitty or modifyOtherKeys) as reported by the
	// terminal: Shift+Enter is distinguishable only with disambiguation.
	kbdKnown bool
	kbdFlags int

	// Synchronized output (DEC 2026): bubbletea queries it at start and
	// wraps paints itself when supported; the app records the answer.
	syncKnown, syncOutput bool
	// lightBG: the terminal reported a light background or colour scheme
	// (the Auto theme follows it).
	lightBG bool

	// Per-session scroll memory (tui/94): the viewport is restored when
	// the session comes back in this process.
	sid    string
	scroll map[string]transcript.ScrollPos

	// Notifications already sent, by (session, state, revision).
	notified map[string]bool
	// lastBusy is the previous busy state (a turn finishing notifies).
	lastBusy bool

	// Transcript mode (tmode.go) and its exit: the letter right after
	// leaving must not land in the composer (TERM-08).
	leftAt      time.Time
	interceptor bool
	// A transcript search still indexing (PERF-TUI-17): searchWorking
	// while a searchWorkMsg is on its way; searchMiss is the query whose
	// "No matches" toast waits for the search to complete.
	searchWorking bool
	searchMiss    string
	// indexWork is the time the pending search's slices took; a search
	// that took 20 ms or more says `indexed in Nms` until indexedUntil
	// (Claude Code's warmSearchIndex notice).
	indexWork    time.Duration
	indexedMs    int64
	indexedUntil time.Time

	// Mouse (mouse.go).
	drag dragState
	lay  screenLayout

	// focusView is the /focus view (TERM-10).
	focusView bool
	// themeErr is the last hot-reload error (shown once).
	themeErr string
}

// screenLayout records where the last Render put the regions (for mouse
// hit testing). Render is otherwise pure; these are plain numbers.
type screenLayout struct {
	transH int // transcript rows from the top of the screen
	// menuOver is how many of the transcript's last rows the "/" and
	// "@" menu covers: they cannot be selected, so a copy never holds
	// lines from behind the menu (Claude Code 2.1.347, D347-41).
	menuOver int
	compTop  int // first composer row (-1: no composer)
	compH    int // composer rows drawn
	compMax  int // composer row budget (the composer scrolls beyond it)
	panelH   int // rows of the Panel dialog right above the composer rule
	paneTop  int // first row of a modal pane (0: none)
	screen   bool
	// dockX and dockW place the side diff panel (dockW 0: none); dockH
	// is how many rows it takes from the top.
	dockX, dockW, dockH int
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case tea.FocusMsg, tea.BlurMsg, tea.KeyboardEnhancementsMsg, tea.ModeReportMsg, themeMsg,
			tea.BackgroundColorMsg, uv.DarkColorSchemeEvent, uv.LightColorSchemeEvent:
			return handleTerminalMsg
		}
		return nil
	})
}

// themeMsg carries a reloaded theme (or the reload error).
type themeMsg struct {
	th  *theme.Theme
	err error
}

func handleTerminalMsg(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.FocusMsg:
		m.ti.blurred = false
		return m.reloadTheme()
	case tea.BlurMsg:
		m.ti.blurred, m.ti.blurAt = true, m.now
	case tea.BackgroundColorMsg:
		m.followScheme(msg.IsDark())
	case uv.DarkColorSchemeEvent:
		m.followScheme(true)
	case uv.LightColorSchemeEvent:
		m.followScheme(false)
	case tea.KeyboardEnhancementsMsg:
		m.ti.kbdKnown, m.ti.kbdFlags = true, msg.Flags
		m.o.Term.KittyKeys = msg.SupportsKeyDisambiguation()
	case tea.ModeReportMsg:
		if msg.Mode == ansi.ModeSynchronizedOutput {
			m.ti.syncKnown = true
			m.ti.syncOutput = msg.Value == ansi.ModeReset || msg.Value == ansi.ModeSet
		}
	case themeMsg:
		if msg.err != nil {
			if e := msg.err.Error(); e != m.ti.themeErr {
				m.ti.themeErr = e
				m.toasts.Show("Theme not reloaded: "+term.Sanitize(e, term.Inline), m.now, 5*time.Second)
			}
			return nil
		}
		m.ti.themeErr = ""
		if msg.th != nil && msg.th != m.th {
			m.th = msg.th
			m.comp.SetTheme(msg.th)
		}
	}
	return nil
}

// The Auto theme ("Auto (match terminal)") follows the terminal, as
// Claude Code does: the background colour is asked at start, and DEC
// mode 2031 makes the terminal report every later change of its colour
// scheme (CSI ? 997 ; 1|2 n).
func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		if m.o.Term.Linear {
			return nil
		}
		return tea.Batch(tea.RequestBackgroundColor, tea.Raw(ansi.SetModeLightDark))
	})
}

// followScheme records the terminal's scheme and, on the Auto theme,
// shows the matching built-in theme.
func (m *Model) followScheme(dark bool) {
	auto := strings.EqualFold(strings.TrimSpace(m.themeName()), "auto")
	m.o.Term.DarkBG, m.ti.lightBG = dark, !dark
	if !auto {
		return
	}
	if t, _ := m.resolveTheme("auto"); t != nil {
		m.showTheme(t)
	}
}

// underTmux: Claude Code asks for DEC 2026 but never emits it under
// tmux, whose own redraw already groups a paint.
func underTmux() bool {
	v, _ := lookupEnv("TMUX")
	return v != ""
}

// reloadTheme re-reads the theme (custom theme files change while the
// terminal is in the background; design §6.2). The read happens in a
// command, never in Update or View.
func (m *Model) reloadTheme() tea.Cmd {
	if m.ti.lightBG && strings.EqualFold(strings.TrimSpace(m.themeName()), "auto") {
		return nil // Auto follows the terminal, not a file
	}
	load := m.o.ReloadTheme
	if p, ok := m.findPluginTheme(m.themeName()); ok {
		load = func() (*theme.Theme, error) { return m.loadPluginTheme(p) } // EXT-13
	}
	if load == nil {
		return nil
	}
	return func() tea.Msg {
		th, err := load()
		return themeMsg{th: th, err: err}
	}
}

// frozen reports the blur freeze: unfocused for at least 2 s.
func (m *Model) frozen() bool {
	return m.ti.blurred && m.now.Sub(m.ti.blurAt) >= blurFreeze
}

// Focused reports whether the terminal has focus (true until a BlurMsg).
func (m *Model) Focused() bool { return !m.ti.blurred }

// KeyDisambiguation reports whether the terminal distinguishes
// Shift+Enter from Enter (kitty keyboard protocol or modifyOtherKeys),
// and whether it answered at all.
func (m *Model) KeyDisambiguation() (supported, known bool) {
	return m.ti.kbdKnown && m.ti.kbdFlags != 0, m.ti.kbdKnown
}

// SyncOutput reports the terminal's DEC 2026 answer.
func (m *Model) SyncOutput() (supported, known bool) { return m.ti.syncOutput, m.ti.syncKnown }

// windowTitle is `sxh · <session name>` with a state badge (TERM-14):
// `· working`, `· needs you`, `· offline`. At most 60 cells, sanitised.
func (m *Model) windowTitle() string {
	info := m.s.Info()
	name := info.Name
	if name == "" {
		name = m.s.ID()
	}
	// terminalTitleFromRename false: a name given with /rename leaves the
	// tab on the generated topic title (the last name this client saw
	// before the rename; none: plain "sxh").
	at := feature[autoTitle](m, "auto_title")
	if info.Metadata["name_source"] != "user" {
		at.sid, at.name = info.ID, info.Name
	} else if !m.prefs.Bool(prefs.TitleFromRename, true) {
		name = ""
		if at.sid == info.ID {
			name = at.name
		}
	}
	title := "sxh"
	if name != "" {
		title += " · " + term.Sanitize(name, term.Inline)
	}
	for _, d := range titleDecorators { // e.g. TUI-3's "(2) " waiting count
		title = d(m, title)
	}
	if b := m.titleBadge(); b != "" {
		title = term.TruncateWith(title, 60-term.Width(b)-3, "…") + " · " + b
	}
	return term.SanitizeTitle(term.TruncateWith(title, 60, "…"))
}

// autoTitle is the last generated session name this client saw.
type autoTitle struct{ sid, name string }

func (m *Model) titleBadge() string {
	switch {
	case m.needsUser():
		return "needs you"
	case m.s.Conn().State == state.ConnReconnecting || m.s.Conn().State == state.ConnClosed:
		return "offline"
	case m.busy() && m.builtinOn(builtinTitleMark):
		return "working"
	}
	return ""
}

// needsUser reports an approval or question waiting on this client.
func (m *Model) needsUser() bool {
	if len(m.s.PendingApprovals()) > 0 && m.o.Role.CanApprove() {
		return true
	}
	t := m.s.ActiveTurn()
	return t != nil && t.Status == state.TurnWaitingForInput && m.o.Role.CanSubmit()
}

// progressBar is the OSC 9;4 state (TERM-15): indeterminate while a turn
// runs, warning while it waits on the user, off otherwise.
func (m *Model) progressBar() *tea.ProgressBar {
	if !m.o.Progress || !m.builtinOn(builtinTerminalProgress) {
		return nil
	}
	switch {
	case m.needsUser():
		return &tea.ProgressBar{State: tea.ProgressBarWarning, Value: 100}
	case m.busy():
		return &tea.ProgressBar{State: tea.ProgressBarIndeterminate}
	}
	return &tea.ProgressBar{State: tea.ProgressBarNone}
}

// afterUpdate runs once at the end of every Update: notifications and the
// per-session scroll memory.
func (m *Model) afterUpdate() tea.Cmd {
	// Start-up hints (tmux options) are the second footer row
	// (startupWarningRow, LAUNCH-18), not a toast.
	return tea.Batch(m.rememberScroll(), m.notify())
}

// rememberScroll saves the viewport per session and restores it when the
// mirror switches to a session seen before in this process.
//
// A saved row older than the loaded tail (PERF-HIST-05) is restored once
// the older pages are in; the view follows the bottom meanwhile.
func (m *Model) rememberScroll() tea.Cmd {
	if m.ti.scroll == nil {
		m.ti.scroll = map[string]transcript.ScrollPos{}
	}
	var cmd tea.Cmd
	sid := m.s.ID()
	if sid != m.ti.sid {
		if p, ok := m.ti.scroll[sid]; ok && m.ti.sid != "" {
			if !p.Follow && p.Key != "" && m.s.HasOlder() && !m.tr.HasKey(p.Key) {
				cmd = m.whenHistory(func(m *Model) tea.Cmd {
					if m.s.ID() == sid {
						m.tr.SetScroll(p)
					}
					return nil
				})
			}
			m.tr.SetScroll(p)
		}
		m.ti.sid = sid
	}
	if sid != "" && !m.inTranscriptMode() {
		m.ti.scroll[sid] = m.tr.Scroll()
	}
	return cmd
}

// notify raises a notification when a turn ends while the terminal is
// unfocused (TERM-16; off by default, D14). Each (session, turn, status)
// notifies once. Requests that wait for a human (approvals, questions,
// plans) have their own alert, Options.Notify (notify.go, PERM-15), so
// nothing rings twice.
func (m *Model) notify() tea.Cmd {
	busy := m.busy()
	finished := m.ti.lastBusy && !busy
	m.ti.lastBusy = busy
	ch := m.o.TurnNotify
	if ch == "" || ch == term.NotifyNone || !m.ti.blurred {
		return nil
	}
	if !finished {
		return nil
	}
	key, body := "done:", "turn finished"
	if t := m.lastTurn(); t != nil {
		key += t.ID + ":" + string(t.Status)
		switch t.Status {
		case state.TurnFailed:
			body = "turn failed"
		case state.TurnInterrupted, state.TurnCancelled:
			body = "turn interrupted"
		}
	}
	key = m.s.ID() + "|" + key
	if m.ti.notified == nil {
		m.ti.notified = map[string]bool{}
	}
	if m.ti.notified[key] {
		return nil
	}
	m.ti.notified[key] = true
	name := m.s.Info().Name
	if name == "" {
		name = m.s.ID()
	}
	seq := term.NotifySeq(term.ResolveNotify(ch, m.getenv), "sxh · "+name, body, m.o.Term.InTmux)
	if seq == "" {
		return nil
	}
	return tea.Raw(seq)
}

// lastTurn is the newest turn.
func (m *Model) lastTurn() *state.Turn {
	ts := m.s.Turns()
	for i := len(ts) - 1; i >= 0; i-- {
		// A queued prompt the running turn took (mid-turn delivery) never
		// ran: its CANCELLED status says nothing about the turn.
		if ts[i].Error != "delivered_mid_turn" {
			return ts[i]
		}
	}
	return nil
}

// env reads the environment the terminal probe saw (the process
// environment when none was recorded).
func (m *Model) getenv(k string) (string, bool) {
	if m.o.Term.Env != nil {
		return m.o.Term.Env(k)
	}
	return os.LookupEnv(k)
}

// editorName is the editor's name (Claude Code's basename of the first
// word that is no flag), "" with no editor.
func (m *Model) editorName() string {
	argv := m.editorArgv()
	if len(argv) == 0 {
		return ""
	}
	// Claude Code 2.1.337: the first word that is no flag (nor a
	// Windows /switch or start/cmd), its base name.
	for _, w := range argv {
		if strings.HasPrefix(w, "-") || (strings.HasPrefix(w, "/") && !strings.Contains(w[1:], "/")) {
			continue
		}
		b := w
		if i := strings.LastIndexByte(b, '/'); i >= 0 {
			b = b[i+1:]
		}
		switch strings.ToLower(b) {
		case "start", "cmd", "cmd.exe":
			continue
		}
		return b
	}
	name := argv[0]
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// editorHint is Claude Code 2.1.337's `open in <editor>` of the
// detailed transcript: the editor's name when it has at most 8
// characters, else (or with no editor) `open in editor`.
func (m *Model) editorHint() string {
	if n := m.editorName(); n != "" && len([]rune(n)) <= 8 {
		return "open in " + n
	}
	return "open in editor"
}

// editorLookPath finds a program on PATH (tests replace it).
var editorLookPath = exec.LookPath

// editorArgv is the editor command as Claude Code 2.1.337 resolves it:
// $VISUAL, else $EDITOR, else the first of code (run as `code -w`), vi
// and nano found on PATH; nil when there is none.
func (m *Model) editorArgv() []string {
	for _, k := range []string{"VISUAL", "EDITOR"} {
		if v, ok := m.getenv(k); ok && strings.TrimSpace(v) != "" {
			return strings.Fields(v)
		}
	}
	for _, c := range []string{"code", "vi", "nano"} {
		if _, err := editorLookPath(c); err == nil {
			if c == "code" {
				return []string{"code", "-w"}
			}
			return []string{c}
		}
	}
	return nil
}

// Synchronized output (TERM-13). bubbletea asks the terminal about DEC
// mode 2026 at start and wraps each paint in begin/end when the terminal
// says it supports it. For a terminal that misreports the mode (paints
// that freeze or tear), the setting sxhTui.synchronizedOutput: false or
// SXH_TUI_SYNC_OUTPUT=0 is the fallback: the answer is dropped, so every
// paint is written plainly; ctrl+l still clears and repaints in full.
func (m *Model) syncOutputAllowed() bool {
	if v, ok := syncOutputEnv(); ok {
		return v
	}
	if _, set := m.prefs.Raw(prefs.SynchronizedOutput); !set && underTmux() {
		return false
	}
	return m.prefs.Bool(prefs.SynchronizedOutput, true)
}

var lookupEnv = os.LookupEnv

func syncOutputEnv() (on, set bool) {
	v, ok := lookupEnv("SXH_TUI_SYNC_OUTPUT")
	if !ok || v == "" {
		return false, false
	}
	switch strings.ToLower(v) {
	case "0", "false", "off", "no":
		return false, true
	}
	return true, true
}

// dropSyncOutputReport is the program filter of the fallback: the mode
// 2026 report never reaches bubbletea, which then never enables it.
func dropSyncOutputReport(_ tea.Model, msg tea.Msg) tea.Msg {
	if r, ok := msg.(tea.ModeReportMsg); ok && r.Mode == ansi.ModeSynchronizedOutput {
		return nil
	}
	return msg
}
