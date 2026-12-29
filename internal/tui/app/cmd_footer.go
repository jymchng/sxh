package app

import (
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/btw"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Footer focus, the agent panel and the ← entry to the hub (BG-02,
// AGENT-06, KEY rows for footer focus, HUB-01/14).
//
// ↓ on the last row of the composer (outside history) focuses the
// footer, as in Claude Code 2.1.337 (docs/cc-parity/agent-panel.md §4):
// the background-tasks pill when there is one, else the panel's `main`
// row. ↓ goes on to `main` and the agent rows, ↑ goes back the same way
// and past the top returns to the composer. Enter opens (the tasks pane,
// a child's transcript, main), x stops a running agent or clears a
// finished row, Esc returns to the composer. Any other key returns to
// the composer and acts there.
//
// ← on an empty composer opens the hub when it is a solo keypress, as
// in Claude Code 2.1.341 (HUB-01).

// footerCtx is the keymap context of the focused footer.
const footerCtx keymap.Context = "footer"

// soloGap is how close another key must come to a ← for both to count
// as one terminal read: Claude Code's ← opens the agents view only when
// it is the only key of its read (2.1.337 Qx: soloKeypress =
// F(O,Ca)===1; a burst `Left Left` in one write does nothing, live
// 2.1.341). bubbletea hands sxh one key at a time, so a ← waits soloGap
// for a key of the same read; one that came within soloGap before it
// counts too. Tests set it to 0 (no wait).
var soloGap = 8 * time.Millisecond

// soloNow is the clock of soloGap: the wall clock, not the model's.
var soloNow = time.Now

// leftSoloMsg resolves a pending ← (seq: the key's number).
type leftSoloMsg struct{ seq int }

// footState is the footer's per-model state (feature[T]).
type footState struct {
	focus *hub.Focus // nil: the composer has the focus
	// cleared are the finished panel rows the user removed with x.
	cleared map[string]bool
	// wfSeen are the workflows this client saw running: their rows stay
	// in the panel when they end.
	wfSeen map[string]bool
	// Idle teammates (hub/panel_idle.go): hidden are the ones whose
	// rows left the panel, expanded shows the folded ones (Enter on
	// `N idle agents`, until Esc or the focus leaves the panel), and
	// selID is the child id of the selected panel row when the focus
	// was last at row selRow ("" = main): the selection follows that
	// agent when the rows change.
	hidden   hub.IdleHidden
	expanded bool
	selID    string
	selRow   int
	// needYou counts other sessions waiting for the user and others the
	// other sessions the overview knows (HUB-14); `← for agents` shows
	// until showUntil.
	needYou, others int
	showUntil       time.Time
	// fromHub: the sessions the agents view handed the screen back to
	// (ValAgentsLead).
	fromHub map[string]bool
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
			m.syncSel()
			return strconv.Itoa(f.Row)
		}
		return ""
	})
	RegisterStatusValue(hub.ValNeedYou, func(m *Model) string {
		if n := foot(m).needYou; n > 0 && m.leftOpensAgents() {
			return strconv.Itoa(n)
		}
		return ""
	})
	RegisterStatusValue(hub.ValDone, func(m *Model) string {
		if st := foot(m); st.done > 0 && st.needYou == 0 && m.now.Before(st.doneUntil) && m.leftOpensAgents() {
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
	RegisterStatusValue(hub.ValPanel, func(m *Model) string {
		if !m.panelShown() {
			return ""
		}
		// A finished workflow's row is reached with ↓ but has no
		// `↓ to manage` of its own (Claude Code 2.1.358, live).
		n := 0
		for _, a := range m.panelRows() {
			if !hub.IsWorkflowRow(a) || a.Live() {
				n++
			}
		}
		return strconv.Itoa(n)
	})
	RegisterStatusValue(hub.ValPanelResume, func(m *Model) string {
		if !m.panelShown() {
			return ""
		}
		if rows := m.panelRows(); len(rows) == 1 && !hub.IsFold(rows[0]) && rows[0].Status == state.AgentCancelled {
			return "1"
		}
		return ""
	})
	RegisterStatusValue(hub.ValPill, func(m *Model) string { return m.pillText() })
	RegisterStatusValue(hub.ValPanelHint, func(m *Model) string {
		f := m.focus()
		if f == nil || f.Pill != hub.PillAgents || !m.panelShown() {
			return ""
		}
		stopAll := ""
		if ks := m.keys.KeysFor(keymap.Global, keymap.AgentsStopAll); len(ks) > 0 {
			stopAll = ks[0]
		}
		m.syncSel()
		collapsible := foot(m).expanded && m.foldable() > hub.IdleFoldAfter
		h := hub.PanelHintFold(m.panelRows(), f.Row, m.viewing(), stopAll, m.w, m.runningAgents(), collapsible)
		// Claude Code cuts the hint with an ellipsis inside the row's
		// two-column margins.
		return term.TruncateWith(h, max(m.w-4, 1), m.g.Ellipsis)
	})
	RegisterStatusValue(hub.ValSubagentsHint, func(m *Model) string {
		if hub.SubagentsHintAt(m.panelSession(), m.panelRows(), m.now) {
			return "1"
		}
		return ""
	})
	RegisterStatusValue(hub.ValForAgents, func(m *Model) string {
		// Claude Code shows `← for agents` for 10 s from the moment the
		// session's screen mounts, other sessions or not: at start, and
		// again each time the agents view hands the screen back
		// (backFromHub). A prompt does not hide it (2.1.337 ize():
		// agentsHintExpired after k0n=1e4 ms; 2.1.341 live: shown 2 s
		// after start until ~10 s, shown 0.8 s after Esc from the agents
		// view, gone 11.5 s after it). sxh's leftArrowOpensAgents
		// preference can turn the hint off.
		if st := foot(m); m.now.Before(st.showUntil) && m.leftOpensAgents() {
			return "1"
		}
		return ""
	})
	RegisterStatusValue(hub.ValAgentsLead, func(m *Model) string {
		// A session that runs in the background: its "background"
		// setting (the agents view's tasks, `sxh --bg`), or one the
		// agents view handed the screen back to (it moved there with ←).
		if m.s.Config("background") == "true" || foot(m).fromHub[m.s.ID()] {
			return "1"
		}
		return ""
	})
	RegisterActionHandler(keymap.FooterFocus, func(m *Model, key string) tea.Cmd {
		if !m.focusFooter() {
			m.toasts.Show("No background tasks or agents", m.now, 2*time.Second)
		}
		return nil
	})
	RegisterBelowFooter(func(m *Model, w int) []string {
		if !m.panelShown() {
			return nil
		}
		sel := -1
		if f := m.focus(); f != nil && f.Pill == hub.PillAgents {
			m.syncSel()
			sel = f.Row
		}
		// A child view keeps the panel of its root (AGENT-08). A blank
		// row separates the panel from the footer (Claude Code).
		list, tree := m.panelTree()
		rows := hub.PanelViewTree(m.env(), list, tree, w, m.panelMaxRows(), m.viewing(), "main", sel, subStatus(m).deco)
		if len(rows) == 0 {
			return nil
		}
		return append([]string{""}, rows...)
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
		next := hub.NextLinger(m.panelSession(), m.now)              // a finished row leaves
		idle := st.hidden.Next(m.panelSession(), m.viewing(), m.now) // an idle teammate's row leaves
		for _, t := range []time.Time{st.showUntil, st.doneUntil, st.cueUntil, idle, hub.NextSubagentsHint(m.panelSession(), m.panelRows(), m.now)} {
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

// panelRows are the panel's rows under `main` (row i+1 of the focus; 0 =
// main): the agents and, while idle teammates fold, the fold row, which
// is not an agent (hub.IsFold); see panelTree.
func (m *Model) panelRows() []*state.Subagent {
	rows, _ := m.panelTree()
	return rows
}

// panelAgents are the agents the panel lists (panelRows without the
// fold row).
func (m *Model) panelAgents() []*state.Subagent {
	var out []*state.Subagent
	for _, a := range m.panelRows() {
		if !hub.IsFold(a) && !hub.IsWorkflowRow(a) {
			out = append(out, a)
		}
	}
	return out
}

// foldable counts the panel's idle teammates that may fold.
func (m *Model) foldable() int {
	rows, _ := m.panelTreeAll()
	return hub.Foldable(rows, m.viewing())
}

// panelTree is panelTreeAll with the idle teammates folded: more than
// hub.IdleFoldAfter of them leave one `N idle agents` row, unless the
// panel is expanded.
func (m *Model) panelTree() ([]*state.Subagent, hub.PanelTree) {
	rows, tree := m.panelTreeAll()
	return hub.FoldIdle(rows, m.viewing(), foot(m).expanded), tree
}

// syncSel keeps the panel's selection on the selected agent while the
// rows change under it (Claude Code follows the agent by id; one that
// got folded leaves the selection on the fold row). A selection a key
// moved is taken as it is.
func (m *Model) syncSel() {
	st := foot(m)
	f := st.focus
	if f == nil || f.Pill != hub.PillAgents {
		st.selID, st.selRow = "", 0
		return
	}
	rows := m.panelRows()
	idAt := func(row int) string {
		if row > 0 && row <= len(rows) {
			return rows[row-1].ChildID
		}
		return ""
	}
	note := func() {
		f.Row = max(min(f.Row, len(rows)), 0)
		st.selID, st.selRow = idAt(f.Row), f.Row
	}
	if f.Row != st.selRow || st.selID == "" || idAt(f.Row) == st.selID {
		note()
		return
	}
	for i, a := range rows {
		if a.ChildID == st.selID {
			f.Row = i + 1
			note()
			return
		}
	}
	if all, _ := m.panelTreeAll(); hub.Folded(all, m.viewing(), st.selID) {
		for i, a := range rows {
			if hub.IsFold(a) {
				f.Row = i + 1
			}
		}
	}
	note()
}

// panelTreeAll is the panel's rows in their tree: main's children, and
// while an agent is viewed, as in Claude Code 2.1.353 (AGENT-37), the
// agents the viewed one started, its siblings and its ancestors, less
// the finished rows the user cleared and the idle teammates whose rows
// left. The agents below main's children
// come from the root's session.tree (polled while a child is viewed),
// the viewed agent's own ones from its mirror when it has them.
func (m *Model) panelTreeAll() ([]*state.Subagent, hub.PanelTree) {
	ps, viewing := m.panelSession(), m.viewing()
	hidden := &foot(m).hidden
	hidden.Update(ps, viewing, m.now)
	var path []string
	if viewing != "" {
		if path = ps.Agents().PathTo(viewing); path == nil {
			path = []string{viewing}
		}
	}
	onPath := map[string]bool{}
	for _, id := range path {
		onPath[id] = true
	}
	cleared := foot(m).cleared
	filter := func(list []*state.Subagent) []*state.Subagent {
		out := list[:0:0]
		for _, a := range list {
			switch {
			case onPath[a.ChildID]:
			case a.Type == hub.WorkflowAgentType:
				continue // its workflow has the row
			case hidden.Hidden(a):
				continue
			case cleared[a.ChildID] && !a.Live():
				continue
			}
			out = append(out, a)
		}
		return out
	}
	keep := ""
	if len(path) > 0 {
		keep = path[0]
	}
	top := filter(hub.PanelRowsAt(ps, keep, m.now))
	if len(path) == 0 {
		return append(top, m.workflowRows(ps)...), nil
	}
	kids := func(id string) []*state.Subagent {
		list := ps.Agents().Below(id)
		if id == viewing && m.s.ID() == viewing && len(m.s.Agents().All()) > 0 {
			list = mergeAgents(list, m.s.Agents().All())
		}
		return filter(list)
	}
	return hub.PanelTreeRows(top, path, kids, m.now)
}

// workflowRows are the panel rows of the session's workflows: the
// running ones, and the finished ones this client saw running until
// their panel was opened from the row or x cleared them (Claude Code
// 2.1.358, live).
func (m *Model) workflowRows(ps *state.Session) []*state.Subagent {
	st := foot(m)
	var out []*state.Subagent
	runs := ps.Workflows()
	for i := len(runs) - 1; i >= 0; i-- { // oldest first
		w := runs[i]
		row := hub.WorkflowRow(w)
		switch {
		case w.Running():
			if st.wfSeen == nil {
				st.wfSeen = map[string]bool{}
			}
			st.wfSeen[w.TaskID] = true
		case !st.wfSeen[w.TaskID] || st.cleared[row.ChildID]:
			continue
		}
		out = append(out, row)
	}
	return out
}

// mergeAgents is tree, with the records of live that are also there
// replacing them (the viewed session's own mirror is fresher than the
// polled tree) and the ones it lacks added, in start order.
func mergeAgents(tree, live []*state.Subagent) []*state.Subagent {
	byID := map[string]*state.Subagent{}
	for _, a := range live {
		byID[a.ChildID] = a
	}
	out := make([]*state.Subagent, 0, len(tree)+len(live))
	seen := map[string]bool{}
	for _, a := range tree {
		if l := byID[a.ChildID]; l != nil {
			a = l
		}
		seen[a.ChildID] = true
		out = append(out, a)
	}
	for _, a := range live {
		if !seen[a.ChildID] {
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i].StartedAt, out[j].StartedAt
		return !x.IsZero() && !y.IsZero() && x.Before(y)
	})
	return out
}

// runningAgents counts the agents of the whole tree that run (main's
// children and every agent below them): Claude Code offers stop-all
// while more than one runs.
func (m *Model) runningAgents() int {
	n := 0
	for _, a := range m.panelSession().Agents().All() {
		if a.Live() {
			n++
		}
		n += a.Descendants
	}
	return n
}

// panelShown reports that the screen has room for the agent panel.
func (m *Model) panelShown() bool { return m.h >= 16 }

// panelMaxRows is how many agent rows the panel shows at once: Claude
// Code's 5, fewer on a short screen.
func (m *Model) panelMaxRows() int {
	if m.h < 30 {
		return 3
	}
	return hub.PanelMaxRows
}

// pills are the footer parts ↓ reaches: the background-tasks pill, then
// the agent panel.
func (m *Model) pills() []string {
	n := 0
	if m.panelShown() {
		n = len(m.panelRows())
		if n == 0 && m.viewing() != "" {
			n = 1 // a child view keeps the panel for its `main` row
		}
	}
	return hub.Pills(m.pillText(), n)
}

// pillText is the background-tasks pill, counted on the panel's session
// (the root while a child is viewed, as Claude Code keeps main's pill in
// an agent's view): its shells and monitors, the shells its agents run
// (Claude Code lists them under Shells, `running · general-purpose
// subagent`), and its running background agents.
func (m *Model) pillText() string {
	s := m.panelSession()
	b := s.Background()
	shells, agents := b.RunningShells(), 0
	for _, a := range m.panelRows() {
		shells += a.RunningShells()
		if a.Live() && a.Background {
			agents++
		}
	}
	text := hub.PillText(shells, b.ActiveMonitors(), agents, s.RunningWorkflows())
	if autoSetup(m).running {
		// The scan of /auto-mode-setup is a background task of this
		// client: alone it names itself, as in Claude Code.
		if text == "" {
			return dialogs.SetupPillText
		}
		return hub.PillText(shells, b.ActiveMonitors(), agents+1, s.RunningWorkflows())
	}
	return text
}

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
	m.syncSel()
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
		if m.comp.Browsing() || !m.comp.OnLastRow() {
			return composer.Result{}, false
		}
		if m.focusFooter() {
			return composer.Result{Handled: true}, true
		}
	case "left":
		// An empty prompt, a mode prefix alone included (Claude Code
		// 2.1.341: `!` with nothing after it opens the agents view).
		if m.comp.Value() != "" {
			return composer.Result{}, false
		}
		return m.leftPressed(), true
	}
	return composer.Result{}, false
}

// leftPressed is ← on an empty composer: the ← gesture.
func (m *Model) leftPressed() composer.Result {
	if !m.leftOpensAgents() {
		return composer.Result{}
	}
	m.leftGesture(false)
	return composer.Result{Handled: true}
}

// leftGesture is Claude Code 2.1.341's ← gesture into the hub (2.1.337
// WFs; live 2.1.341): one solo ← on an empty prompt opens it, at once,
// during a turn and with queued messages too; a ← that came with other
// keys in one read does nothing. 2.1.341 no longer absorbs a ← within 1 s
// of the last one, nor asks for a second press after attaching
// (`Ambiguous ←, press again to detach` and the absorb are gone from its
// bundle; live: ←, Esc, ← within 0.7 s opens the agents view again).
// fromBtw: the ← came from the /btw pane, which closes first.
func (m *Model) leftGesture(fromBtw bool) tea.Cmd {
	st := hubUI(m)
	st.leftPend, st.leftBtw = 0, false
	if soloGap <= 0 {
		return m.leftFire(fromBtw)
	}
	if !st.prevKeyAt.IsZero() && st.keyAt.Sub(st.prevKeyAt) < soloGap {
		// Not solo: Claude Code moves the cursor (nothing on an empty
		// prompt) and opens nothing.
		return nil
	}
	st.leftPend, st.leftBtw = st.keySeq, fromBtw
	return nil
}

// leftFire opens the hub for a solo ← (closing the /btw pane first when
// the ← came from it).
func (m *Model) leftFire(fromBtw bool) tea.Cmd {
	var cmd tea.Cmd
	if fromBtw {
		p, _ := m.dlg.Get(btw.ID).(*btw.Panel)
		if p == nil {
			return nil
		}
		cmd = p.Close()
		m.dlg.Remove(btw.ID)
	}
	m.toasts.Clear()
	return tea.Batch(cmd, m.openHub(false))
}

// noteKey numbers each key press and keeps when the last two came, for
// the ← gesture's solo test.
func (m *Model) noteKey() {
	st := hubUI(m)
	st.keySeq++
	st.prevKeyAt, st.keyAt = st.keyAt, soloNow()
}

// focusFooter focuses the first footer part (the pill, else the panel's
// `main` row); false when there is none.
func (m *Model) focusFooter() bool {
	pills := m.pills()
	if len(pills) == 0 {
		return false
	}
	// Claude Code selects the pill first, and `main` when there is no
	// pill, in main and in a child's view (live captures run2-01,
	// run3-01, run2-19).
	foot(m).focus = &hub.Focus{Pill: pills[0], Row: 0}
	if pills[0] == hub.PillAgents && hub.OnlyWorkflowRows(m.panelRows(), m.viewing()) {
		foot(m).focus.Row = 1 // no `main` row above workflow rows alone
	}
	m.dlg.Push(&footerFocus{m: m})
	return true
}

// unfocusFooter gives the focus back to the composer; leaving the panel
// folds its idle teammates again.
func (m *Model) unfocusFooter() {
	st := foot(m)
	st.focus, st.expanded = nil, false
	st.selID, st.selRow = "", 0
	m.dlg.Remove(footerFocusID)
}

// clearPanelRow takes a finished row out of the panel.
func (m *Model) clearPanelRow(id string) {
	st := foot(m)
	if st.cleared == nil {
		st.cleared = map[string]bool{}
	}
	st.cleared[id] = true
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
		f.Pill, f.Row = pills[0], 0
	}
	if f.Pill != hub.PillAgents {
		foot(m).expanded = false
	}
	m.syncSel()
	return nil
}

func (d *footerFocus) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	// Claude Code's Footer context: footer:up, down, next, previous,
	// openSelected, clearSelection and close (keybindings.json rebinds
	// them).
	switch a {
	case keymap.AppEscape, keymap.FooterClearSelection:
		// Esc on an expanded panel folds the idle teammates again, and
		// keeps the focus while they still fold (Claude Code).
		m, st := d.m, foot(d.m)
		if f := st.focus; st.expanded && f != nil && f.Pill == hub.PillAgents && m.foldable() > hub.IdleFoldAfter {
			m.syncSel()
			st.expanded = false
			m.syncSel()
			return true, nil
		}
		m.unfocusFooter()
		return true, nil
	case keymap.FooterPrevious:
		return d.act("left")
	case keymap.FooterNext:
		return d.act("right")
	case keymap.FooterUp:
		return d.act("up")
	case keymap.FooterDown:
		return d.act("down")
	case keymap.FooterOpenSelected:
		return d.act("enter")
	case keymap.FooterClose:
		return d.act("x")
	}
	return false, nil
}

// act applies one footer move; false leaves the key to the composer.
func (d *footerFocus) act(move string) (bool, tea.Cmd) {
	m := d.m
	f := m.focus()
	if f == nil {
		m.unfocusFooter()
		return false, nil
	}
	pills := m.pills()
	has := func(p string) bool {
		for _, q := range pills {
			if q == p {
				return true
			}
		}
		return false
	}
	m.syncSel()
	rows := m.panelRows()
	switch move {
	case "left", "right":
		// Claude Code moves between the footer's pills with ←/→; sxh has
		// one (the panel is reached with ↓), so the keys stay here.
		return true, nil
	case "up":
		noMain := hub.OnlyWorkflowRows(rows, m.viewing())
		switch {
		case f.Pill == hub.PillAgents && f.Row > 1, f.Pill == hub.PillAgents && f.Row > 0 && !noMain:
			f.Row--
		case f.Pill == hub.PillAgents && has(hub.PillTasks):
			f.Pill, f.Row = hub.PillTasks, 0
			foot(m).expanded = false // the focus left the panel
		default:
			m.unfocusFooter()
		}
		return true, nil
	case "down":
		switch {
		case f.Pill == hub.PillTasks && has(hub.PillAgents):
			f.Pill, f.Row = hub.PillAgents, 0
			if hub.OnlyWorkflowRows(rows, m.viewing()) {
				f.Row = 1 // no `main` row above workflow rows alone
			}
		case f.Pill == hub.PillTasks:
			// Nothing under the pill: ↓ opens the tasks pane (Claude
			// Code).
			m.unfocusFooter()
			return true, m.openTasks()
		case f.Row < len(rows):
			f.Row++
		}
		return true, nil
	case "enter":
		// Enter opens the row in the conversation view; the focus stays
		// in the panel on the opened row (AGENT-07).
		switch {
		case f.Pill == hub.PillTasks && strings.Contains(m.pillText(), "dynamic workflow"):
			// Only workflows run: the pill opens /workflows.
			m.unfocusFooter()
			return true, tea.Batch(seedWorkflows(m), m.Push(dialogs.NewWorkflows()))
		case f.Pill == hub.PillTasks:
			m.unfocusFooter()
			return true, m.openTasks()
		case f.Row == 0:
			if m.viewing() == "" {
				return true, nil // main is shown
			}
			return true, m.returnToParentFocused()
		case f.Row > 0 && f.Row <= len(rows) && hub.IsFold(rows[f.Row-1]):
			// `N idle agents`: Enter lists them; the selection stays
			// where it is, on the first of them.
			foot(m).expanded = true
			return true, nil
		case f.Row > 0 && f.Row <= len(rows) && hub.IsWorkflowRow(rows[f.Row-1]):
			// A workflow's row opens its panel; a finished one leaves
			// the list with that.
			a := rows[f.Row-1]
			if !a.Live() {
				m.clearPanelRow(a.ChildID)
			}
			m.unfocusFooter()
			return true, tea.Batch(seedWorkflows(m), m.Push(dialogs.NewWorkflowsOn(hub.WorkflowRowTask(a))))
		case f.Row > 0 && f.Row <= len(rows):
			id := rows[f.Row-1].ChildID
			if id == m.viewing() {
				return true, nil
			}
			return true, m.viewChildFocused(id)
		}
		return true, nil
	case "x":
		switch {
		case f.Pill == hub.PillTasks:
			m.unfocusFooter()
			return true, m.openTasks()
		case f.Row > 0 && f.Row <= len(rows):
			a := rows[f.Row-1]
			if hub.IsFold(a) {
				return true, nil // not an agent: nothing to stop
			}
			if a.ChildID == m.viewing() {
				break // the viewed row: x is text for the composer (Claude Code)
			}
			if hub.IsWorkflowRow(a) {
				if a.Live() {
					return true, func() tea.Msg { return dialogs.WorkflowStopIntent{TaskID: hub.WorkflowRowTask(a)} }
				}
				m.clearPanelRow(a.ChildID)
				if f.Row--; f.Row == 0 && len(rows) == 1 {
					m.unfocusFooter()
				}
				return true, nil
			}
			if !a.Live() && !hub.TeamIdle(a) {
				// An idle teammate is on the team: x stops it below.
				// x clears a finished row; the selection moves up.
				st := foot(m)
				if st.cleared == nil {
					st.cleared = map[string]bool{}
				}
				st.cleared[a.ChildID] = true
				f.Row--
				return true, nil
			}
			return true, m.stopTask(dialogs.TaskStopIntent{Kind: dialogs.TaskAgent, ID: a.ChildID, Label: a.Label()})
		default:
			return true, nil
		}
	}
	return false, nil
}

func (d *footerFocus) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	m := d.m
	if m.focus() == nil {
		m.unfocusFooter()
		return false, nil
	}
	if msg.Keystroke() == "space" {
		if handled, cmd := d.act("enter"); handled {
			return true, cmd
		}
	}
	// Anything else goes back to the composer and acts there.
	m.unfocusFooter()
	return true, m.compResult(m.comp.HandleKey(msg))
}

func init() {
	// A ← waiting for its solo test: wait soloGap, then fire unless
	// another key came meanwhile.
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		st := hubUI(m)
		if st.leftPend == 0 || st.leftWait {
			return nil
		}
		st.leftWait = true
		seq, gap := st.leftPend, soloGap
		return func() tea.Msg {
			time.Sleep(gap)
			return leftSoloMsg{seq: seq}
		}
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(leftSoloMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			st := hubUI(m)
			r := msg.(leftSoloMsg)
			st.leftWait = false
			if st.leftPend != r.seq {
				return nil
			}
			fromBtw := st.leftBtw
			st.leftPend, st.leftBtw = 0, false
			if st.keySeq != r.seq || !m.leftOpensAgents() {
				return nil // another key came in the same read
			}
			if !fromBtw && (m.hub() != nil || m.comp.Value() != "") {
				return nil
			}
			return m.leftFire(fromBtw)
		}
	})
}
