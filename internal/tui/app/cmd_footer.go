package app

import (
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Footer focus, the agent panel and the ← entry to the hub (BG-02,
// AGENT-06, KEY rows for footer focus, HUB-01/14).
//
// ↓ on the last row of the composer (outside history) focuses the footer: the agents panel when
// agents run, else the tasks pill. ←/→ move between pills, ↑ goes back,
// Enter opens (the tasks pane, a child's transcript), x stops. Any other
// key returns to the composer and acts there.
//
// ← on an empty composer shows `press ← again for the agent list` and a
// second ← within 3 s opens the hub.

// footerCtx is the keymap context of the focused footer.
const footerCtx keymap.Context = "footer"

const leftWindow = 3 * time.Second

// footState is the footer's per-model state (feature[T]).
type footState struct {
	focus *hub.Focus // nil: the composer has the focus
	// needYou counts other sessions waiting for the user and others the
	// other sessions the overview knows (HUB-14); `← for agents` shows
	// until showUntil when there are some.
	needYou, others int
	showUntil       time.Time
	// done is how many other sessions finished a turn successfully at
	// the last overview that had any (`← N done` until doneUntil, while
	// none needs the user); status is each one's last hub status.
	done      int
	doneUntil time.Time
	status    map[string]string
	// cue colours the need-you count until cueUntil: "awaiting" (the
	// count changed) or "done" (a session finished); dim otherwise.
	// needKnown is false until the first overview.
	cue       string
	cueUntil  time.Time
	needKnown bool
}

// cueFor is how long `← N done` and the coloured need-you count show:
// Claude Code's footer hint (hee, 2.5 s; agents-panel-live.md §7).
const cueFor = 2500 * time.Millisecond

// reducedMotion reports the motion setting is not full (Claude Code's
// prefersReducedMotion: no footer cues).
func (m *Model) reducedMotion() bool { return m.o.Motion != anim.MotionFull }

// noteOverview updates the footer cues from an overview: need sessions
// wait for the user and succeeded finished a turn since the last one
// (Claude Code's $G). Nothing is cued on the first overview or with
// reduced motion.
func (st *footState) noteOverview(need, succeeded int, now time.Time, reduced bool) {
	needChanged := st.needKnown && need != st.needYou
	st.needKnown = true
	if need == 0 && succeeded > 0 && !reduced {
		st.cue, st.cueUntil = "", time.Time{}
		st.done, st.doneUntil = succeeded, now.Add(cueFor)
		return
	}
	if need == 0 || (!needChanged && succeeded == 0) || reduced {
		return
	}
	if !needChanged && st.cue == "awaiting" && now.Before(st.cueUntil) {
		return
	}
	st.done, st.doneUntil = 0, time.Time{}
	st.cue, st.cueUntil = "done", now.Add(cueFor)
	if needChanged {
		st.cue = "awaiting"
	}
}

func foot(m *Model) *footState { return feature[footState](m, "tui5.footer") }

func init() {
	keymap.RegisterContext(footerCtx, keymap.Global)
	RegisterSetupHook(func(m *Model) tea.Cmd {
		m.comp.AddInterceptor(func(c *composer.Model, msg tea.KeyPressMsg) (composer.Result, bool) {
			return m.footerIntercept(msg)
		})
		return nil
	})
	RegisterStatusValue(hub.ValFocus, func(m *Model) string {
		if f := m.focus(); f != nil {
			return f.Pill
		}
		return ""
	})
	RegisterStatusValue(hub.ValFocusRow, func(m *Model) string {
		if f := m.focus(); f != nil {
			return strconv.Itoa(f.Row)
		}
		return ""
	})
	RegisterStatusValue(hub.ValNeedYou, func(m *Model) string {
		if n := foot(m).needYou; n > 0 {
			return strconv.Itoa(n)
		}
		return ""
	})
	RegisterStatusValue(hub.ValDone, func(m *Model) string {
		if st := foot(m); st.done > 0 && st.needYou == 0 && m.now.Before(st.doneUntil) {
			return strconv.Itoa(st.done)
		}
		return ""
	})
	RegisterStatusValue(hub.ValNeedCue, func(m *Model) string {
		if st := foot(m); st.needYou > 0 && m.now.Before(st.cueUntil) {
			return st.cue
		}
		return ""
	})
	RegisterStatusValue(hub.ValAgents, func(m *Model) string {
		if childView(m) == nil {
			return ""
		}
		return strconv.Itoa(m.panelSession().Agents().Running())
	})
	RegisterStatusValue(hub.ValForAgents, func(m *Model) string {
		if st := foot(m); st.others > 0 && m.now.Before(st.showUntil) {
			return "1"
		}
		return ""
	})
	// Ctrl+N (history:next) on the last row acts as Down there: past the
	// draft, outside history, it focuses the footer (KEY-08). Down itself
	// goes through footerIntercept; a selected queued prompt keeps it.
	RegisterKeyHook(func(m *Model, msg tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
		if a != keymap.HistoryNext || msg.Keystroke() == "down" || queueUI(m).sel != nil {
			return nil, false
		}
		if m.comp.Browsing() || m.comp.Searching() || !m.comp.DownEdge(msg, string(a)) {
			return nil, false
		}
		return nil, m.focusFooter()
	})
	RegisterActionHandler(keymap.FooterFocus, func(m *Model, key string) tea.Cmd {
		if !m.focusFooter() {
			m.toasts.Show("No background tasks or agents", m.now, 2*time.Second)
		}
		return nil
	})
	RegisterBelowFooter(func(m *Model, w int) []string {
		if m.h < 16 {
			return nil
		}
		maxRows := 5
		if m.h < 30 {
			maxRows = 3
		}
		sel := -1
		if f := m.focus(); f != nil && f.Pill == hub.PillAgents {
			sel = f.Row
		}
		// A child view keeps the panel of its root (AGENT-08).
		return hub.PanelView(m.env(), m.panelSession(), w, maxRows, m.viewing(), "main", sel)
	})
	RegisterLiveSection(LiveSection{Name: "agents-waiting", Priority: 40, Render: func(m *Model, w int, o LiveOpts) []string {
		r := hub.WaitingRow(m.env(), m.s)
		if r == "" || o.PaneOpen {
			return nil
		}
		if o.Spinner {
			return []string{r}
		}
		return []string{r, ""}
	}})
	RegisterDeadlineHook(func(m *Model) time.Time {
		// Tick once per second while agents run (elapsed in the panel).
		if m.panelSession().Agents().Running() > 0 {
			return m.now.Truncate(time.Second).Add(time.Second)
		}
		st := foot(m)
		next := hub.NextLinger(m.panelSession(), m.now) // a finished row leaves
		for _, t := range []time.Time{st.showUntil, st.doneUntil, st.cueUntil} {
			if m.now.Before(t) && (next.IsZero() || t.Before(next)) {
				next = t
			}
		}
		return next
	})
}

func (m *Model) focus() *hub.Focus { return foot(m).focus }

// panelSession is the session whose agents the panel lists: the root
// while one of its children is viewed (its parked mirror, kept fresh by
// the tree poll), else the viewed session.
func (m *Model) panelSession() *state.Session {
	if cv := childView(m); cv != nil {
		if p := hubUI(m).parked[cv.parentID]; p != nil {
			return p.s
		}
	}
	return m.s
}

// viewing is the child shown in the conversation view ("" = main).
func (m *Model) viewing() string {
	if cv := childView(m); cv != nil {
		return cv.childID
	}
	return ""
}

// panelRows are the panel's agent rows (row i+1 of the focus; 0 = main).
func (m *Model) panelRows() []*state.Subagent {
	return hub.PanelRowsAt(m.panelSession(), m.viewing(), m.now)
}

// pills are the footer pills shown.
func (m *Model) pills() []string { return hub.Pills(m.s, len(m.panelRows())) }

// panelRowOf is the focus row of a child ("" = main).
func (m *Model) panelRowOf(childID string) int {
	if childID == "" {
		return 0
	}
	for i, a := range m.panelRows() {
		if a.ChildID == childID {
			return i + 1
		}
	}
	return 0
}

// refocusPanel puts the focus back in the agent panel on a row after the
// view changed (Enter keeps the focus there, AGENT-07).
func (m *Model) refocusPanel(childID string) {
	if m.dlg.Get(footerFocusID) == nil {
		m.dlg.Push(&footerFocus{m: m})
	}
	foot(m).focus = &hub.Focus{Pill: hub.PillAgents, Row: m.panelRowOf(childID)}
}

// footerIntercept sees composer keys first.
func (m *Model) footerIntercept(msg tea.KeyPressMsg) (composer.Result, bool) {
	if m.comp.MenuOpen() {
		return composer.Result{}, false
	}
	switch msg.Keystroke() {
	case "down":
		// Down past the last row of the draft, outside history, whatever
		// the draft holds (Claude Code; composer-keys.md row D4).
		if m.comp.Browsing() || m.comp.Searching() || !m.comp.OnLastRow() {
			return composer.Result{}, false
		}
		if m.focusFooter() {
			return composer.Result{Handled: true}, true
		}
	case "left":
		if !m.comp.Empty() {
			return composer.Result{}, false
		}
		return m.leftPressed(), true
	}
	return composer.Result{}, false
}

// leftPressed implements the double ← into the hub.
func (m *Model) leftPressed() composer.Result {
	st := hubUI(m)
	if !st.leftAt.IsZero() && m.now.Sub(st.leftAt) < leftWindow {
		st.leftAt = time.Time{}
		m.toasts.Clear()
		m.openHub(false)
		return composer.Result{Handled: true}
	}
	st.leftAt = m.now
	return composer.Result{Handled: true, Toast: "press ← again for the agent list", ToastFor: leftWindow}
}

// focusFooter focuses the first pill; false when there is none.
func (m *Model) focusFooter() bool {
	pills := m.pills()
	if len(pills) == 0 {
		return false
	}
	f := &hub.Focus{Pill: pills[0], Row: -1}
	if f.Pill == hub.PillAgents {
		// The first row that is not the one shown: the first agent on
		// main, `main` in a child view (cc live captures 13, 19).
		f.Row = 0
		if m.viewing() == "" && len(m.panelRows()) > 0 {
			f.Row = 1
		}
	}
	foot(m).focus = f
	m.dlg.Push(&footerFocus{m: m})
	return true
}

func (m *Model) unfocusFooter() {
	foot(m).focus = nil
	m.dlg.Remove(footerFocusID)
}

const footerFocusID = "footer-focus"

// footerFocus holds the keys while the footer is focused. It draws
// nothing itself (Panel placement): the footer and the panel read the
// focus from the model.
type footerFocus struct{ m *Model }

func (d *footerFocus) ID() string                              { return footerFocusID }
func (d *footerFocus) Placement() dialogs.Placement            { return dialogs.Panel }
func (d *footerFocus) Modal() bool                             { return true }
func (d *footerFocus) Contexts() []keymap.Context              { return []keymap.Context{footerCtx} }
func (d *footerFocus) View(env dialogs.Env, w, h int) []string { return nil }
func (d *footerFocus) Height(env dialogs.Env, w int) int       { return 0 }
func (d *footerFocus) Sync(env dialogs.Env, ch state.Change) tea.Cmd {
	m := d.m
	f := m.focus()
	pills := m.pills()
	if f == nil || len(pills) == 0 {
		m.unfocusFooter()
		return nil
	}
	ok := false
	for _, p := range pills {
		ok = ok || p == f.Pill
	}
	if !ok {
		f.Pill, f.Row = pills[0], -1
	}
	if f.Pill == hub.PillAgents {
		f.Row = max(min(f.Row, len(m.panelRows())), 0)
	}
	return nil
}

func (d *footerFocus) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.AppEscape:
		d.m.unfocusFooter()
		return true, nil
	}
	return false, nil
}

func (d *footerFocus) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	m := d.m
	f := m.focus()
	if f == nil {
		m.unfocusFooter()
		return false, nil
	}
	pills := m.pills()
	idx := 0
	for i, p := range pills {
		if p == f.Pill {
			idx = i
		}
	}
	rows := m.panelRows()
	switch msg.Keystroke() {
	case "left", "right":
		if len(pills) > 1 {
			if msg.Keystroke() == "left" {
				idx = (idx + len(pills) - 1) % len(pills)
			} else {
				idx = (idx + 1) % len(pills)
			}
			f.Pill, f.Row = pills[idx], -1
		}
		return true, nil
	case "up":
		if f.Pill == hub.PillAgents && f.Row > 0 {
			f.Row--
			return true, nil
		}
		m.unfocusFooter()
		return true, nil
	case "down":
		if f.Pill == hub.PillAgents && f.Row < len(rows) {
			f.Row++
		}
		return true, nil
	case "enter", "space":
		// Enter opens the row in the conversation view; the focus stays
		// in the panel on the opened row (AGENT-07).
		switch {
		case f.Pill == hub.PillTasks:
			m.unfocusFooter()
			return true, m.Push(dialogs.NewTasks())
		case f.Row == 0:
			if m.viewing() == "" {
				return true, nil // main is shown
			}
			return true, m.returnToParentFocused()
		case f.Row > 0 && f.Row <= len(rows):
			id := rows[f.Row-1].ChildID
			if id == m.viewing() {
				return true, nil
			}
			return true, m.viewChildFocused(id)
		}
		return true, nil
	case "f":
		// `f` on a running agent row brings it to the foreground and
		// opens it; the focus stays on its row (KEY-08, AGENT-07).
		if f.Pill == hub.PillAgents && f.Row > 0 && f.Row <= len(rows) {
			a := rows[f.Row-1]
			if !a.Live() {
				return true, nil
			}
			return true, tea.Batch(m.viewChildFocused(a.ChildID), m.foregroundAgent(a.ChildID))
		}
		return true, nil
	case "x":
		if f.Pill == hub.PillAgents && f.Row > 0 && f.Row <= len(rows) {
			a := rows[f.Row-1]
			if !a.Live() {
				return true, nil
			}
			return true, m.stopTask(dialogs.TaskStopIntent{Kind: dialogs.TaskAgent, ID: a.ChildID, Label: a.Label()})
		}
		if f.Pill == hub.PillTasks {
			m.unfocusFooter()
			return true, m.Push(dialogs.NewTasks())
		}
		return true, nil
	}
	// Anything else goes back to the composer and acts there.
	m.unfocusFooter()
	return true, m.compResult(m.comp.HandleKey(msg))
}
