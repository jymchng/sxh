package app

import (
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/diffview"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// toastMsg shows a toast (from commands and async results).
type toastMsg struct {
	text string
	d    time.Duration
}

func toast(text string, d time.Duration) tea.Cmd {
	return func() tea.Msg { return toastMsg{text, d} }
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case tea.KeyPressMsg, uv.UnknownEvent:
		// The pieces of a split mouse report are not keys (D348-23).
		if out := m.filterMouseTail(msg); len(out) != 1 || out[0] != msg {
			var cmds []tea.Cmd
			for _, o := range out {
				_, c := m.update(o)
				cmds = append(cmds, c)
			}
			return m, tea.Batch(cmds...)
		}
	}
	return m.update(msg)
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if f, ok := msg.(anim.FrameMsg); ok && !m.ticker.Accept(f) {
		// A stale frame (a newer one is armed) changes nothing, not even
		// the clock, so the cached frame stands (PERF-TUI-14).
		return m, nil
	}
	if _, ok := msg.(searchWorkMsg); ok && !m.tr.SearchPending() {
		// Nothing left to index: the frame stands (PERF-TUI-17).
		m.ti.searchWorking = false
		return m, nil
	}
	m.dirty()
	m.now = m.clock.Now()
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tea.ResumeMsg:
		cmd = tea.ClearScreen
	case daemonlink.EventsMsg:
		cmd = m.applyEvents(msg)
		if m.ccEnvTrue("CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT") {
			// The whole screen is drawn again after new output, not
			// only its changed lines (for terminals that lose lines).
			cmd = tea.Batch(cmd, tea.ClearScreen)
		}
	case daemonlink.ConnMsg:
		cmd = m.applyConn(msg)
	case daemonlink.GapMsg:
		ch := m.s.SkipGap()
		m.tr.Sync(m.s, ch)
		m.toasts.Show(fmt.Sprintf("%d events could not be loaded from sxh-daemon", max(msg.Got-msg.After-1, 1)), m.now, 5*time.Second)
		cmd = m.syncDialogs(ch)
	case rpcMsg:
		cmd = m.rpcDone(msg)
	case cdTrustMsg:
		cmd = m.cdTrusted(msg)
	case toastMsg:
		m.toasts.Show(msg.text, m.now, msg.d)
	case dialogs.CloseMsg:
		var took bool
		if m.dlg.Remove(msg.ID) {
			if text, ok := midTurnDismissals[msg.ID]; ok && msg.Toast == "" && !msg.Done {
				m.midTurnDismissed(msg.ID, text)
			}
			cmd, took = m.onDialogClose(msg.ID, msg.Toast)
		}
		if !took && msg.Toast != "" {
			m.toasts.Show(msg.Toast, m.now, 4*time.Second)
		}
	case dialogs.DecideIntent:
		cmd = m.decide(msg)
	case anim.FrameMsg: // accepted above
		cmd = m.runFrameHooks()
	case searchWorkMsg:
		m.searchWork()
	case term.PanicMsg:
		m.exit.Err = fmt.Errorf("panic: %v\n%s", msg.Value, msg.Stack)
		return m, tea.Quit
	case quitMsg:
		m.quiting = true
		return m, tea.Quit
	case tea.KeyPressMsg:
		was, multi := m.comp.HistoryIndex(), m.draftMultiline()
		cmd = m.handleKey(msg)
		m.historyHint(was)
		m.draftEditorHint(multi) // editor_hint.go
		if m.ccEnvTrue("CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT") {
			cmd = tea.Batch(cmd, tea.ClearScreen)
		}
	case tea.PasteMsg:
		multi := m.draftMultiline()
		cmd = m.handlePaste(msg.Content)
		m.draftEditorHint(multi)
	case tea.MouseWheelMsg:
		if m.wheelPanel(msg) {
			break
		}
		if d := m.dlg.Top(); d != nil && d.Modal() {
			if wh, ok := d.(interface{ Wheel(up bool) }); ok {
				// A modal list that scrolls (the Ctrl+R picker).
				if msg.Button == tea.MouseWheelUp || msg.Button == tea.MouseWheelDown {
					wh.Wheel(msg.Button == tea.MouseWheelUp)
				}
				break
			}
		}
		if l := m.ti.lay; l.dockW > 0 && msg.X >= l.dockX && msg.Y < l.dockH {
			// The wheel over the side diff panel scrolls its diffs.
			if msg.Button == tea.MouseWheelUp {
				dockUI(m).dock.ScrollBody(-diffview.DockListStep)
			} else if msg.Button == tea.MouseWheelDown {
				dockUI(m).dock.ScrollBody(diffview.DockListStep)
			}
			break
		}
		if m.wheelSideways(msg) {
			break
		}
		if msg.Button == tea.MouseWheelUp {
			m.tr.ScrollBy(-m.wheelStep(-1))
		} else if msg.Button == tea.MouseWheelDown {
			m.tr.ScrollBy(m.wheelStep(1))
		}
	default:
		if h := lookupMsgHandler(msg); h != nil {
			cmd = h(m, msg)
		}
	}
	if m.quiting {
		return m, cmd
	}
	return m, tea.Batch(cmd, m.runUpdateHooks(msg), m.arm(), m.afterUpdate(), m.armSearchWork(msg), m.pageOlderIfNear())
}

// UpdateHook runs after every Update (extension seam: features that react
// to state rather than to one message, for example opening a pane for a
// pending daemon request). It must be cheap and idempotent.
type UpdateHook func(m *Model, msg tea.Msg) tea.Cmd

var updateHooks []UpdateHook

// RegisterUpdateHook adds a hook run after every Update. Call from init().
func RegisterUpdateHook(h UpdateHook) { updateHooks = append(updateHooks, h) }

// quitMsg ends the program after cleanup.
type quitMsg struct{}

func quit() tea.Msg { return quitMsg{} }

// applyEvents feeds a daemonlink batch into the mirror.
func (m *Model) applyEvents(msg daemonlink.EventsMsg) tea.Cmd {
	if msg.SessionID != "" && msg.SessionID != m.s.ID() {
		return nil
	}
	var ch state.Change
	var hooked []tea.Cmd
	for _, ev := range msg.Events {
		if ev.Received.IsZero() {
			ev.Received = m.now
		}
		if ev.Sequence > 0 && !msg.Replay && !ev.OccurredAt.IsZero() {
			m.observeSkew(ev.Received.Sub(ev.OccurredAt))
		}
		ch = ch.Merge(m.s.Apply(ev))
		if !msg.Replay {
			hooked = append(hooked, m.eventHooks(ev)...)
		}
	}
	if msg.Replay {
		ch.NewItems = 0
	}
	m.tr.Sync(m.s, ch)
	cmds := append([]tea.Cmd{m.syncDialogs(ch)}, hooked...)
	if ch.Approvals || ch.Reset {
		m.openPendingApprovals()
	}
	for _, fn := range changeHooks {
		cmds = append(cmds, fn(m, ch))
	}
	if ch.Turns {
		cmds = append(cmds, m.drainQueue())
	}
	return tea.Batch(cmds...)
}

// observeSkew tracks the client-server clock offset (design §4.4).
func (m *Model) observeSkew(d time.Duration) {
	if !m.skewKnown || d < m.skew {
		m.skew, m.skewKnown = d, true
	}
}

// serverNow converts local now to the daemon's clock for elapsed counters.
func (m *Model) serverNow() time.Time {
	if !m.skewKnown || m.skew < 0 {
		return m.now
	}
	return m.now.Add(-m.skew)
}

func (m *Model) applyConn(msg daemonlink.ConnMsg) tea.Cmd {
	c := state.Conn{State: msg.State, Attempt: msg.Attempt}
	if msg.Err != nil {
		c.Err = msg.Err.Error()
	}
	if msg.RetryIn > 0 {
		c.RetryAt = m.now.Add(msg.RetryIn)
	}
	prev := m.s.Conn()
	if msg.State != state.ConnConnected {
		c.Since = prev.Since
		if c.Since.IsZero() {
			c.Since = m.now
		}
	}
	if msg.Resumed && prev.State == state.ConnConnected {
		// The connection came back within the quiet window (a daemon
		// restart): nothing was shown, so nothing changes on screen;
		// feature state is read again, as after any reconnect.
		return m.runAttachHooks()
	}
	ch := m.s.SetConn(c)
	cmd := m.syncDialogs(ch)
	if msg.State == state.ConnConnected && prev.State != state.ConnConnected {
		// Any transition to connected sends what waited: prompts typed
		// before the first connection (and the launch prompt) too. A
		// reconnect also re-reads feature state (attach hooks).
		var reattach tea.Cmd
		if prev.State == state.ConnReconnecting {
			m.toasts.Show("reconnected to sxh-daemon", m.now, 3*time.Second)
			reattach = m.runAttachHooks()
		}
		return tea.Batch(cmd, m.drainQueue(), reattach)
	}
	return cmd
}

// syncDialogs lets every dialog react to a state change.
func (m *Model) syncDialogs(ch state.Change) tea.Cmd {
	var cmds []tea.Cmd
	env := m.env()
	for _, d := range m.dlg.All() {
		cmds = append(cmds, d.Sync(env, ch))
	}
	return tea.Batch(cmds...)
}

// openPendingApprovals pushes a permission pane for each pending approval
// that has none yet (oldest first, so the newest is on top).
func (m *Model) openPendingApprovals() {
	for _, a := range m.s.PendingApprovals() {
		id := dialogs.PermissionID(a.ID)
		if m.dlg.Get(id) != nil {
			continue
		}
		m.dlg.Push(dialogs.NewPermission(m.env(), a, dialogs.PermissionOptions{
			ClientID:   m.o.Link.ClientID(),
			CanApprove: m.o.Role.CanApprove(),
			Role:       string(m.o.Role),
		}))
		m.comp.CloseMenu()
	}
}

// arm schedules the next frame from every visible animation deadline.
func (m *Model) arm() tea.Cmd {
	now := m.now
	// Sized for every deadline at once: arm runs after every message,
	// and growing the slice cost five allocations a call (PERF-TUI-15).
	ds := make([]time.Time, 0, 8+len(deadlineHooks))
	if m.busy() && !m.frozen() && !m.inTranscriptMode() {
		// The spinner row's next change (glyph, shimmer, pulse, ramp,
		// stall, elapsed second), converted from server to local time.
		sp := m.spinner()
		if d := sp.Anim.Deadline(sp.Now); !d.IsZero() {
			ds = append(ds, d.Add(now.Sub(sp.Now)))
		}
	}
	o := m.trOptions() // once: it reads several preferences
	if !m.frozen() && m.tr.Animating(m.s, o) {
		ds = append(ds, anim.NextBoundary(time.Time{}, now, anim.BlinkPeriod/2))
	}
	ds = append(ds, m.tr.HintDeadline(m.s, o))
	if d := m.toasts.DeadlineAt(now); d.After(now) {
		// An expired toast keeps its text: its past deadline would
		// re-arm a frame every MinInterval for nothing.
		ds = append(ds, d)
	}
	for _, at := range []time.Time{m.ctrlCAt, m.ctrlDAt, m.escAt} {
		if !at.IsZero() && now.Sub(at) < doublePress {
			ds = append(ds, at.Add(doublePress))
		}
	}
	if d := m.againDeadline(); !d.IsZero() {
		ds = append(ds, d)
	}
	if c := m.s.Conn(); c.State == state.ConnReconnecting && !c.RetryAt.IsZero() && c.RetryAt.After(now) {
		ds = append(ds, anim.NextBoundary(c.RetryAt, now, time.Second))
	}
	for _, a := range m.s.PendingApprovals() {
		if !a.ExpiresAt.IsZero() && a.ExpiresAt.Sub(now) < 5*time.Minute+time.Second {
			ds = append(ds, anim.NextBoundary(a.ExpiresAt, now, time.Second))
		}
	}
	for _, fn := range deadlineHooks {
		ds = append(ds, fn(m))
	}
	// Deadlines in the past (e.g. the serverNow skew) are clamped by Arm.
	d := anim.Earliest(ds...)
	if d.IsZero() {
		return nil
	}
	if !d.After(now) {
		d = now.Add(anim.MinInterval)
	}
	return m.ticker.Arm(now, d)
}

// turnStart is the turn's server start time (falling back to creation).
func (m *Model) turnStart(t *state.Turn) time.Time {
	if t.StartedAt != nil {
		return *t.StartedAt
	}
	if !t.CreatedAt.IsZero() {
		return t.CreatedAt
	}
	return m.serverNow()
}

// rpcMsg is the result of an RPC started by the app.
type rpcMsg struct {
	op    string
	tag   string
	err   error
	value any
}

func (m *Model) rpc(op, tag string, fn func() (any, error)) tea.Cmd {
	return func() tea.Msg {
		v, err := fn()
		return rpcMsg{op: op, tag: tag, err: err, value: v}
	}
}

// rpcDone reports RPC outcomes; failures show the daemon's error text.
func (m *Model) rpcDone(r rpcMsg) tea.Cmd {
	switch r.op {
	case "turn.submit":
		m.submitDone(r)
		if r.err != nil {
			// Put the prompt back so nothing typed is lost.
			if m.comp.Empty() {
				m.comp.SetValue(r.tag)
			}
			m.toasts.Show("submit failed: "+r.err.Error(), m.now, 6*time.Second)
			return nil
		}
		return m.drainQueue()
	case "permission.decide":
		var ad *daemonlink.AlreadyDecidedError
		if errors.As(r.err, &ad) {
			m.toasts.Show(ad.Error(), m.now, 4*time.Second)
			m.dlg.Remove(dialogs.PermissionID(r.tag))
			return nil
		}
		if r.err != nil {
			if p, ok := m.dlg.Get(dialogs.PermissionID(r.tag)).(*dialogs.Permission); ok {
				p.Failed()
			}
			m.toasts.Show("decision failed: "+r.err.Error(), m.now, 6*time.Second)
		}
		return nil
	}
	if r.err != nil {
		m.toasts.Show(r.op+" failed: "+r.err.Error(), m.now, 6*time.Second)
	}
	return nil
}

// decide sends an approval decision, then cancels the turn when asked.
func (m *Model) decide(d dialogs.DecideIntent) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return m.rpc("permission.decide", d.ApprovalID, func() (any, error) {
		a, err := link.Decide(ctx, d.ApprovalID, daemonlink.Decision{Approve: d.Approve, Note: d.Note, Scope: d.Scope})
		if err == nil && d.CancelTurn && d.TurnID != "" {
			_ = link.Cancel(ctx, sid, d.TurnID)
		}
		return a, err
	})
}

// Now is the model's current time (the app clock at the last Update).
func (m *Model) Now() time.Time { return m.now }

// MsgHandler handles a custom message type (extension seam for later
// features that add their own async results).
type MsgHandler func(m *Model, msg tea.Msg) tea.Cmd

var msgHandlers []func(tea.Msg) MsgHandler

// RegisterMsgHandler adds a matcher returning a handler for messages it
// owns (nil otherwise). Call from init().
func RegisterMsgHandler(match func(tea.Msg) MsgHandler) { msgHandlers = append(msgHandlers, match) }

func lookupMsgHandler(msg tea.Msg) MsgHandler {
	for _, f := range msgHandlers {
		if h := f(msg); h != nil {
			return h
		}
	}
	return nil
}
