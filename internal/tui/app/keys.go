package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
)

// ActionHandler handles a keymap action the built-in router does not know
// (extension seam: register with RegisterActionHandler from init()).
type ActionHandler func(m *Model, key string) tea.Cmd

var actionHandlers = map[keymap.Action]ActionHandler{}

// RegisterActionHandler binds an action to a handler.
func RegisterActionHandler(a keymap.Action, h ActionHandler) { actionHandlers[a] = h }

// stack returns the keymap context stack for the current focus: a modal
// pane's contexts, else the composer's (autocomplete, historySearch, the
// vim modes, composer).
func (m *Model) stack() []keymap.Context {
	if d := m.dlg.Top(); d != nil && d.Modal() {
		return d.Contexts()
	}
	var out []keymap.Context
	if m.kcursorOn() {
		out = append(out, keymap.Selection) // kcursor.go
	}
	if m.afterCardOn() {
		out = append(out, keymap.AfterCard) // aftercard.go
	}
	for _, c := range m.comp.Contexts() {
		out = append(out, keymap.Context(c))
	}
	if dockUI(m).open {
		out = append(out, keymap.DiffPanel) // ctrl+x b
	}
	return out
}

// tooSmall reports the M6 state.
func (m *Model) tooSmall() bool { return (layout.Size{W: m.w, H: m.h}).TooSmall() }

func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	m.noteKey()
	m.toasts.KeyPressed()
	msg = mergedEsc(msg)
	// A modal screen that is a terminal of its own (the output view of a
	// shell job in the hub) takes every key before the keymap.
	if d := m.dlg.Top(); d != nil && d.Modal() && !m.tooSmall() {
		if r, ok := d.(interface {
			RawKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd)
		}); ok {
			if handled, cmd := r.RawKey(m.env(), msg); handled {
				return cmd
			}
		}
	}
	res := m.keys.Resolve(m.stack(), msg, m.now)
	if res.Pending {
		return nil
	}
	// Reserved keys work everywhere, including below the minimum size and
	// inside modal panes.
	switch res.Action {
	case keymap.AppInterrupt:
		// A modal screen with its own Ctrl+C ladder (the hub) goes first.
		if d := m.dlg.Top(); d != nil && d.Modal() && !m.tooSmall() {
			if i, ok := d.(interface {
				Interrupt(env dialogs.Env) (bool, tea.Cmd)
			}); ok {
				if handled, cmd := i.Interrupt(m.env()); handled {
					return cmd
				}
			}
			// Any other dialog: "ctrl+c again to close" (dialog_again.go).
			if !m.kcursorOn() && againDialog(d) {
				return m.dialogAgainKey(d, "ctrl+c")
			}
		}
		return m.ctrlC()
	case keymap.AppRedraw:
		return tea.ClearScreen
	case keymap.AppSuspend:
		return tea.Suspend
	}
	if m.tooSmall() {
		if res.Action == keymap.AppExit {
			return m.ctrlD()
		}
		return nil
	}

	// The ? panel closes on any other key (the key still acts).
	if sh := m.dlg.Get("shortcuts"); sh != nil && res.Action != keymap.AppShortcuts {
		m.dlg.Remove("shortcuts")
	}

	if d := m.dlg.Top(); d != nil && d.Modal() {
		if m.typeaheadKey(d, msg) {
			return nil
		}
		if c, ok := d.(dialogs.TypedCloser); ok && dialogs.TypedText(msg) {
			if before, closes := c.ClosesOnTyping(msg); closes {
				m.dlg.Remove(d.ID())
				cmd, _ := m.onDialogClose(d.ID(), "")
				cmds := []tea.Cmd{cmd}
				for _, r := range before {
					cmds = append(cmds, m.handleKey(tea.KeyPressMsg{Code: r, Text: string(r)}))
				}
				return tea.Batch(append(cmds, m.handleKey(msg))...)
			}
		}
		env := m.env()
		if res.Action == keymap.AppExit && againDialog(d) && !m.dialogTyping(d) {
			return m.dialogAgainKey(d, "ctrl+d") // dialog_again.go
		}
		if res.Action != "" {
			if ok, cmd := d.HandleAction(env, res.Action, res.Key); ok {
				return cmd
			}
		}
		if ok, cmd := d.HandleKey(env, msg); ok {
			return cmd
		}
		// Global actions still apply under a modal pane.
		if res.Action != "" && isGlobal(res.Action) {
			return m.action(res.Action, res.Key, msg)
		}
		if d.Modal() {
			return nil
		}
		// The dialog gave the focus away with this key (the /diff panel
		// on typed text): the composer gets it.
		res = m.keys.Resolve(m.stack(), msg, m.now)
		if res.Pending {
			return nil
		}
	}

	if msg.String() == "enter" {
		m.noteTyped(msg) // a submit ends type-ahead before the submit action runs
	}
	if cmd, ok := m.runKeyHooks(msg, res.Action); ok {
		return cmd
	}
	if res.Action != "" {
		if cmd, ok := m.tryAction(res.Action, res.Key, msg); ok {
			return cmd
		}
	}
	m.noteTyped(msg)
	return m.compResult(m.comp.HandleKey(msg))
}

// isGlobal reports app-level actions honoured under modal panes.
func isGlobal(a keymap.Action) bool {
	switch a {
	case keymap.AppToggleTranscript, keymap.ScrollTop, keymap.ScrollBottom,
		keymap.ScrollHalfPageUp, keymap.ScrollHalfPageDown:
		return true
	case keymap.AgentsStopAll:
		// A permission prompt names the key while background agents run
		// ("ctrl+x ctrl+k twice to stop background agents").
		return true
	}
	return false
}

// historyHint is Claude Code's hint for someone walking the prompt
// history: the second step back in a row shows `ctrl+r to search
// history` on the notifications row for five seconds. was is the
// history index before the key (-1: not browsing).
func (m *Model) historyHint(was int) {
	now := m.comp.HistoryIndex()
	if now <= was {
		if now != was || now < 0 {
			m.histSteps = 0
		}
		return
	}
	m.histSteps++
	if m.histSteps != 2 {
		return
	}
	keys := m.keys.KeysFor(keymap.Composer, keymap.HistorySearchAction)
	if len(keys) == 0 {
		return
	}
	m.toast(keymap.FormatKeys(keys[0])+" to search history", 5*time.Second)
}

func (m *Model) action(a keymap.Action, key string, msg tea.KeyPressMsg) tea.Cmd {
	cmd, _ := m.tryAction(a, key, msg)
	return cmd
}

// tryAction runs an action; ok=false lets the key fall through to the
// composer as editing input.
func (m *Model) tryAction(a keymap.Action, key string, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	// Registered handlers win over the built-in fallbacks below, so a
	// feature can implement an action that ships as "unavailable".
	if h, ok := actionHandlers[a]; ok {
		return h(m, key), true
	}
	switch a {
	case keymap.AppExit:
		if !m.comp.Empty() {
			return nil, false // delete forward
		}
		return m.ctrlD(), true
	case keymap.AppEscape:
		return m.escape(), true
	case keymap.AppShortcuts:
		if !m.comp.Empty() {
			return nil, false
		}
		if m.dlg.Get("shortcuts") != nil {
			m.dlg.Remove("shortcuts")
		} else {
			m.dlg.Push(dialogs.Shortcuts{})
		}
		return nil, true
	case keymap.AppToggleTranscript:
		if d := m.dlg.Top(); d != nil && d.Modal() && d.Placement() != dialogs.Screen {
			m.verbose = !m.verbose // under a modal pane: expand in place
			return nil, true
		}
		return m.toggleTranscriptMode(), true
	case keymap.ScrollTop:
		// The first line of the session: older pages first.
		return m.whenHistory(func(m *Model) tea.Cmd { m.tr.Top(); return nil }), true
	case keymap.ScrollBottom:
		m.tr.Bottom()
		return nil, true
	case keymap.ScrollHalfPageUp:
		m.tr.PageUp()
		return nil, true
	case keymap.ScrollHalfPageDown:
		m.tr.PageDown()
		return nil, true
	case keymap.AppToggleTodos:
		return m.unavailable("the todo list", "todos"), true
	case keymap.AppToggleThinking:
		return m.toggleThinking(), true
	case keymap.AppFastMode:
		// Claude Code's Alt+O (chat:fastMode) shows the /fast panel. The
		// binding is live only where fast mode is (the daemon's
		// session.fast_mode); elsewhere the key is the composer's.
		if !m.gate(gateFastMode) || m.dlg.Get("fast") != nil {
			return nil, false
		}
		return m.openFastPanel(), true
	}
	if strings.HasPrefix(string(a), "command:") {
		return m.runCommand(strings.TrimPrefix(string(a), "command:"), ""), true
	}
	r := m.comp.Do(string(a))
	if !r.Handled {
		return nil, false
	}
	return m.compResult(r), true
}

func (m *Model) unavailable(what, gate string) tea.Cmd {
	m.toasts.Show(what+" needs daemon support ("+gate+")", m.now, 3*time.Second)
	return nil
}

// compResult applies a composer Result.
func (m *Model) compResult(r composer.Result) tea.Cmd {
	switch {
	case r.Toast != "" && r.ToastFooter:
		m.toasts.ShowFooter(r.Toast, m.now, 0)
	case r.Toast != "":
		m.toasts.Show(r.Toast, m.now, r.ToastFor)
	}
	if r.PillDeleted {
		m.ideDismiss() // ide_selection.go
	}
	if r.Submit != nil {
		return m.submit(*r.Submit)
	}
	return nil
}

func (m *Model) handlePaste(text string) tea.Cmd {
	if d := m.dlg.Top(); d != nil && d.Modal() {
		if h := m.hub(); h != nil && d == dialogs.Dialog(h) && h.OutputRunning() {
			// The output view of a shell job: a paste is the job's input.
			h.Paste(text)
			return m.flushJobInput()
		}
		if m.typeaheadPaste(d, text) {
			return nil
		}
		if p, ok := d.(interface{ Paste(string) bool }); ok {
			p.Paste(text)
		}
		return nil
	}
	if ok, cmd := m.pasteImagePath(text); ok {
		return cmd // the path of an image file: an [Image #N] chip
	}
	m.toasts.KeyPressed() // a paste ends an "until the next key" toast
	return m.compResult(m.comp.HandlePaste(text))
}

// ctrlC follows Claude Code's Esc and Ctrl+C table (2.1.337 avo/JH, live
// 2.1.346: docs/cc-parity/captures/cc-2.1.346/esc-ctrlc-table), first
// match wins: stop the viewed agent and return to main; stop the turn;
// take the queued prompts back for editing; cancel a wake-up; clear the
// draft; stop a running "!" command; stop the background agents (and arm
// exit); else arm exit (a second press within 800 ms exits). Design §5.1.
func (m *Model) ctrlC() tea.Cmd {
	if m.kcursorOn() && !m.tooSmall() {
		return m.kcursorCopy() // the keyboard cursor (kcursor.go)
	}
	if !m.ctrlCAt.IsZero() && m.now.Sub(m.ctrlCAt) < doublePress {
		if cmd, ok := m.stillRunningHub(); ok {
			m.ctrlCAt = time.Time{}
			m.toasts.Clear()
			return cmd
		}
		return quit
	}
	var with tea.Cmd
	if !m.tooSmall() {
		if childView(m) != nil { // stop-viewed-agent
			return m.stopViewedAgent()
		}
		if t := m.s.ActiveTurn(); t != nil && m.o.Role.CanSubmit() {
			m.ctrlCAt = m.now
			m.noteStopKey()
			return m.interrupt()
		}
		if cmd, ok := m.editQueued(); ok {
			return cmd
		}
		// A pending wake-up goes first, draft or not (wakeup_interrupt.go).
		if cmd, ok := m.ctrlCWakeup(); ok {
			return cmd
		}
		if !m.comp.Empty() {
			m.comp.Clear()
			m.noteStopKey()
			return nil
		}
		if cmd, ok := m.cancelShell(); ok { // stop-tool-call
			m.noteStopKey()
			return cmd
		}
		// stop-background-work: the agents stop and the press still arms
		// exit (live: `ctrl+c again to exit` under the stopped rows).
		with = m.stopBackgroundAgents()
	}
	m.ctrlCAt = m.now
	m.toasts.ShowFooter("ctrl+c again to exit", m.now, doublePress)
	return with
}

// stopViewedAgent is Ctrl+C in an agent's view: the agent stops when it
// runs, and the view returns to main (Claude Code's stop-viewed-agent:
// `dN(agent)` then `M9`, the exit from the view).
func (m *Model) stopViewedAgent() tea.Cmd {
	var stop tea.Cmd
	if m.s.ActiveTurn() != nil && m.o.Role.CanSubmit() {
		stop = m.interrupt()
	}
	m.noteStopKey()
	back := m.returnToParent()
	if stop == nil {
		return back
	}
	return tea.Batch(stop, back)
}

// editQueued is Claude Code's edit-queued-prompts: with no turn running
// and an empty draft, Esc or Ctrl+C takes the queued prompts back into
// the composer.
func (m *Model) editQueued() (tea.Cmd, bool) {
	if m.s.ActiveTurn() != nil || !m.comp.Empty() || !m.o.Role.CanSubmit() || m.comp.Disabled() != "" {
		return nil, false
	}
	refs := takeable(m.queuedRefs(), false)
	if len(refs) == 0 {
		return nil, false
	}
	m.noteStopKey()
	return m.takeBack(refs), true
}

func (m *Model) ctrlD() tea.Cmd {
	if !m.ctrlDAt.IsZero() && m.now.Sub(m.ctrlDAt) < doublePress {
		return quit
	}
	m.ctrlDAt = m.now
	m.toasts.ShowFooter("ctrl+d again to exit", m.now, doublePress)
	return nil
}

// escape implements the Esc stack (design §5.5; modal panes handled their
// own Esc before this). From the running turn on it follows Claude Code's
// table (see ctrlC): stop the turn, take the queued prompts back, clear
// the draft, stop a running "!" command, cancel a wake-up. An agent's
// view owns its Esc (childMarker.Escape).
func (m *Model) escape() tea.Cmd {
	if m.comp.Escape() { // history search, a menu, an empty "!" command
		return nil
	}
	if d := m.dlg.TopAt(dialogs.Below); d != nil {
		m.dlg.Remove(d.ID())
		return nil
	}
	if d := m.dlg.TopAt(dialogs.Panel); d != nil {
		// A panel may own its Esc (a subagent view returns to its parent).
		if e, ok := d.(interface{ Escape() (bool, tea.Cmd) }); ok {
			if handled, cmd := e.Escape(); handled {
				return cmd
			}
		} else {
			m.dlg.Remove(d.ID())
			return nil
		}
	}
	if m.verbose {
		m.verbose = false
		return nil
	}
	if t := m.s.ActiveTurn(); t != nil && m.o.Role.CanSubmit() {
		m.noteStopKey()
		return m.interrupt()
	}
	if cmd, ok := m.editQueued(); ok {
		return cmd
	}
	if !m.comp.Empty() {
		m.noteStopKey() // a pending wake-up is kept while a draft exists
		if !m.escAt.IsZero() && m.now.Sub(m.escAt) < doublePress {
			m.escAt = time.Time{}
			m.comp.Clear()
			m.toasts.Clear()
			return nil
		}
		m.escAt = m.now
		m.toasts.Show("esc again to clear", m.now, doublePress)
		return nil
	}
	if cmd, ok := m.cancelShell(); ok { // a running "!" command (shell.go)
		m.noteStopKey()
		return cmd
	}
	// A pending wake-up is cancelled (wakeup_interrupt.go).
	if cmd, ok := m.escWakeup(); ok {
		return cmd
	}
	// Esc Esc on an empty composer with no running turn: the
	// app:doubleEscape handler (rewind, TUI-4) when one is registered.
	if h, ok := actionHandlers[ActionDoubleEscape]; ok && !m.busy() {
		if !m.escAt.IsZero() && m.now.Sub(m.escAt) < doublePress {
			m.escAt = time.Time{}
			return h(m, "esc")
		}
		m.escAt = m.now
	}
	return nil
}

// ActionDoubleEscape is the action run by Esc Esc on an empty, idle
// composer (register a handler with RegisterActionHandler).
const ActionDoubleEscape keymap.Action = "app:doubleEscape"

// interrupt cancels the active turn (turn.cancel).
func (m *Model) interrupt() tea.Cmd {
	t := m.s.ActiveTurn()
	if t == nil {
		return nil
	}
	m.noteInterrupt(t) // COMP-32
	ctx, sid, tid := m.ctx, m.s.ID(), t.ID
	cancel := m.interruptCancel(tid) // with restore_prompt when the prompt comes back
	return m.rpc("turn.cancel", tid, func() (any, error) { return nil, cancel(ctx, sid, tid) })
}

// submit sends a prompt or runs a slash command.
func (m *Model) submit(sub composer.Submission) tea.Cmd {
	// Sending scrolls to the bottom, autoScrollEnabled or not.
	m.tr.Bottom()
	if cmd, ok := m.runSubmitHooks(sub); ok {
		return cmd
	}
	if sub.Command != "" {
		if c, ok := commands.Lookup(sub.Command); ok && m.commandEnabled(c) {
			// In a subagent's view built-ins act on the main
			// conversation (childview_commands.go).
			if cmd, handled := m.childViewCommand(c, sub); handled {
				return cmd
			}
			// A command that is not immediate waits for the running
			// turn's end (midturn.go).
			if !runsMidTurn(c, sub.Args) && commands.Availability(c, m.gate) == "" &&
				m.queueWhileBusy(localInput{text: commandLine(sub.Command, sub.Args), kind: inputCommand}) {
				return nil
			}
			return m.runCommand(sub.Command, sub.Args)
		}
		// An unknown name typed while a turn runs waits in the queue
		// like any command and is reported when its turn comes (Claude
		// Code 2.1.341, live).
		if m.queueWhileBusy(localInput{text: commandLine(sub.Command, sub.Args), kind: inputCommand}) {
			m.comp.CloseMenu()
			return nil
		}
		return m.unknownCommand(sub)
	}
	text := strings.TrimRight(sub.Text, "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	m.rememberPastes(text, sub.Parts)
	m.rememberImages(text, sub.Images)
	return m.sendPrompt(text, sub.Queue)
}

// runCommand runs a registered command (unavailable ones toast their
// reason).
func (m *Model) runCommand(name, args string) tea.Cmd {
	c, ok := commands.Lookup(name)
	if !ok {
		m.toasts.Show("Unknown command: /"+name, m.now, 4*time.Second)
		return nil
	}
	if why := commands.Availability(c, m.gate); why != "" {
		m.toasts.Show("/"+c.Name+" · "+why, m.now, 5*time.Second)
		return nil
	}
	if c.Run == nil {
		return nil
	}
	if cmd, asked := m.modsCommandRun(name, args); asked { // mods: command.run
		return cmd
	}
	m.setInvoked(name)
	return c.Run(host{m}, args)
}

// mergedEsc reads Alt+Esc as Esc. A terminal without the kitty keyboard
// protocol (tmux before 3.5, most ssh sessions) sends Esc as the single
// byte ESC, and Esc pressed again before the first byte was read arrives
// as "ESC ESC" in one read, which the decoder reports as Alt+Esc: without
// this the presses were bound to nothing and lost. The number of ESC
// bytes is not known here, so they count as one press.
func mergedEsc(msg tea.KeyPressMsg) tea.KeyPressMsg {
	if msg.Code == tea.KeyEscape && msg.Mod&^(tea.ModAlt|tea.ModMeta) == 0 {
		msg.Mod = 0
	}
	return msg
}
