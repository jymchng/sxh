package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Footer focus, the agent panel and the ← entry to the hub (BG-02,
// AGENT-06, KEY rows for footer focus, HUB-01/14).
//
// ↓ on an empty composer focuses the footer: the agents panel when
// agents run, else the tasks pill. ←/→ move between pills, ↑ goes back,
// Enter opens (the tasks pane, a child's transcript), x stops. Any other
// key returns to the composer and acts there.
//
// ← on an empty composer shows `press ← again for the agent list` and a
// second ← within 3 s opens the hub.

// footerCtx is the keymap context of the focused footer.
const footerCtx keymap.Context = "footer"

const leftWindow = 3 * time.Second

func init() {
	keymap.RegisterContext(footerCtx, keymap.Global)
	RegisterInitHook(func(m *Model) {
		m.SetExt(hub.ExtFootHint, &hub.FootHint{})
		m.comp.AddInterceptor(func(c *composer.Model, msg tea.KeyPressMsg) (composer.Result, bool) {
			return m.footerIntercept(msg)
		})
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
		viewing, main := "", "main"
		if cv := childView(m); cv != nil {
			viewing, main = cv.childID, cv.parentTitle
			return nil // the child view shows its own header
		}
		return hub.PanelView(m.env(), m.s, w, maxRows, viewing, main, sel)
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
		if m.s.Agents().Running() > 0 {
			return m.now.Truncate(time.Second).Add(time.Second)
		}
		if h, _ := m.Ext(hub.ExtFootHint).(*hub.FootHint); h != nil && m.now.Before(h.ShowUntil) {
			return h.ShowUntil
		}
		return time.Time{}
	})
}

func (m *Model) focus() *hub.Focus {
	f, _ := m.Ext(hub.ExtFocus).(*hub.Focus)
	return f
}

// footerIntercept sees composer keys first.
func (m *Model) footerIntercept(msg tea.KeyPressMsg) (composer.Result, bool) {
	if !m.comp.Empty() || m.comp.MenuOpen() {
		return composer.Result{}, false
	}
	switch msg.Keystroke() {
	case "down":
		if _, _, browsing := m.comp.HistoryPosition(); browsing {
			return composer.Result{}, false
		}
		if m.focusFooter() {
			return composer.Result{Handled: true}, true
		}
	case "left":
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
	pills := hub.Pills(m.s)
	if len(pills) == 0 {
		return false
	}
	f := &hub.Focus{Pill: pills[0], Row: -1}
	if f.Pill == hub.PillAgents && len(hub.PanelRows(m.s)) > 0 {
		f.Row = 0
	}
	m.SetExt(hub.ExtFocus, f)
	m.dlg.Push(&footerFocus{m: m})
	return true
}

func (m *Model) unfocusFooter() {
	m.SetExt(hub.ExtFocus, (*hub.Focus)(nil))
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
	pills := hub.Pills(m.s)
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
		f.Row = min(f.Row, len(hub.PanelRows(m.s))-1)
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
	pills := hub.Pills(m.s)
	idx := 0
	for i, p := range pills {
		if p == f.Pill {
			idx = i
		}
	}
	rows := hub.PanelRows(m.s)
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
		if f.Pill == hub.PillAgents && f.Row < len(rows)-1 {
			f.Row++
		}
		return true, nil
	case "enter", "space":
		switch {
		case f.Pill == hub.PillTasks:
			m.unfocusFooter()
			return true, m.Push(dialogs.NewTasks())
		case f.Row < 0 && len(rows) > 0:
			f.Row = 0
			return true, nil
		case f.Row >= 0 && f.Row < len(rows):
			id := rows[f.Row].ChildID
			m.unfocusFooter()
			return true, m.viewChild(id)
		}
		return true, nil
	case "x":
		if f.Pill == hub.PillAgents && f.Row >= 0 && f.Row < len(rows) {
			a := rows[f.Row]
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
