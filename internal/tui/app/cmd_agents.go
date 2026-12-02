package app

import (
	"errors"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Subagent glue (AGENT-*): /agents, the read-only view of a child's
// transcript (Esc returns to the parent; typing sends the child a message
// with session.send_message), and child approvals shown in the parent
// through TUI-3's permission pane.

// childViewState marks the conversation view as a child's transcript.
type childViewState struct {
	childID, parentID, parentTitle, desc, typ string
}

func childView(m *Model) *childViewState {
	cv, _ := m.Ext("tui5.child").(*childViewState)
	return cv
}

var submitOnce sync.Once

func init() {
	commands.Register(&commands.Command{
		Name: "agents", Description: "Show subagents and agent definitions",
		Gate: string(daemonlink.GateSubAgents),
		Run:  func(h commands.Host, args string) tea.Cmd { return h.(host).m.openAgents() },
	})
	commands.Register(&commands.Command{
		Name: "subtask", ArgHint: "<task>", Description: "Start a background subagent with a task",
		Planned: true,
		// BE-E2 starts subagents only from the task tool.
		Requires: "needs an sxhd method to start subagents",
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.TaskViewAgentIntent, childDecideMsg:
		default:
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			switch r := msg.(type) {
			case dialogs.TaskViewAgentIntent:
				m.dlg.Remove(dialogs.TasksID)
				m.dlg.Remove(dialogs.AgentsID)
				return m.viewChild(r.ChildID)
			case childDecideMsg:
				return m.childDecide(r)
			}
			return nil
		}
	})
	RegisterChangeHook(childAttention)
	RegisterLiveRows(func(m *Model, w int) []string {
		cv := childView(m)
		if cv == nil {
			return nil
		}
		g := m.g
		// The hint stays visible; the description and parent shrink.
		tail := " " + g.Sep + " esc to return"
		txt := g.Message + " Viewing " + cv.typ
		if cv.desc != "" {
			txt += " " + g.Sep + " " + cv.desc
		}
		txt += " " + g.Sep + " subagent of " + cv.parentTitle
		txt = term.Sanitize(txt, term.Inline)
		if term.Width(txt)+term.Width(tail) > w && w > term.Width(tail)+12 {
			txt = term.TruncateWith(txt, w-term.Width(tail), g.Ellipsis)
		}
		return []string{m.th.Render(theme.Subtle, term.TruncateWith(txt+tail, w, g.Ellipsis))}
	})
	RegisterInitHook(func(m *Model) {
		submitOnce.Do(func() {
			prev := actionHandlers[keymap.ComposerSubmit]
			RegisterActionHandler(keymap.ComposerSubmit, func(m *Model, key string) tea.Cmd {
				if childView(m) == nil {
					if prev != nil {
						return prev(m, key)
					}
					return m.compResult(m.comp.Do(string(keymap.ComposerSubmit)))
				}
				r := m.comp.Do(string(keymap.ComposerSubmit))
				if r.Submit == nil || r.Submit.Command != "" {
					return m.compResult(r)
				}
				return m.messageChild(r.Submit.Text)
			})
		})
	})
}

// openAgents opens /agents and loads its lists.
func (m *Model) openAgents() tea.Cmd {
	treeGate, defsGate := m.gate(string(daemonlink.GateSessionTree)), m.gate(string(daemonlink.GateAgentDefinitions))
	d := dialogs.NewAgents(treeGate, defsGate)
	cmds := []tea.Cmd{m.Push(d)}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	if treeGate {
		cmds = append(cmds, async(func() func(*Model) tea.Cmd {
			var r struct {
				Root state.TreeNode `json:"root"`
			}
			err := link.Call(ctx, "session.tree", map[string]any{"session_id": sid}, &r)
			return func(m *Model) tea.Cmd {
				if d, ok := m.dlg.Get(dialogs.AgentsID).(*dialogs.Agents); ok {
					if err != nil {
						d.SetTree(nil, rpcErrText(err))
					} else {
						d.SetTree(&r.Root, "")
					}
				}
				if err == nil && m.s.ID() == sid {
					m.s.SeedTree(r.Root)
				}
				return nil
			}
		}))
	}
	if defsGate {
		cmds = append(cmds, async(func() func(*Model) tea.Cmd {
			var r dialogs.AgentDefinitions
			err := link.Call(ctx, "agent.definitions.list", map[string]any{"session_id": sid}, &r)
			return func(m *Model) tea.Cmd {
				if d, ok := m.dlg.Get(dialogs.AgentsID).(*dialogs.Agents); ok {
					if err != nil {
						d.SetDefinitions(nil, rpcErrText(err))
					} else {
						d.SetDefinitions(&r, "")
					}
				}
				return nil
			}
		}))
	}
	return tea.Batch(cmds...)
}

// viewChild shows a child's transcript (AGENT-07); Esc returns.
func (m *Model) viewChild(childID string) tea.Cmd {
	if cv := childView(m); cv != nil && cv.childID == childID {
		return nil
	}
	cv := &childViewState{childID: childID, parentID: m.s.ID(), parentTitle: sessionTitle(m.s), typ: "general-purpose"}
	if prev := childView(m); prev != nil {
		cv.parentID, cv.parentTitle = prev.parentID, prev.parentTitle
	}
	if c := m.s.Agents().Get(childID); c != nil {
		cv.desc, cv.typ = c.Label(), c.TypeName()
		m.s.MarkChildRead(childID)
	}
	return m.switchTo(childID, func(m *Model) tea.Cmd {
		m.SetExt("tui5.child", cv)
		m.dlg.Push(&childMarker{m: m})
		m.comp.SetPlaceholder("Message @" + cv.typ + "…")
		if !m.gate(string(daemonlink.GateMessaging)) {
			m.comp.SetPlaceholder("read only · messaging a subagent needs sxhd messaging")
		}
		return nil
	})
}

// returnToParent leaves a child's view.
func (m *Model) returnToParent() tea.Cmd {
	cv := childView(m)
	if cv == nil {
		return nil
	}
	return m.switchTo(cv.parentID, func(m *Model) tea.Cmd {
		m.SetExt("tui5.child", (*childViewState)(nil))
		return refreshTree(m)
	})
}

// childMarker is the invisible panel of a child's view: it owns Esc.
type childMarker struct{ m *Model }

func (d *childMarker) ID() string                   { return "child-view" }
func (d *childMarker) Placement() dialogs.Placement { return dialogs.Panel }
func (d *childMarker) Modal() bool                  { return false }
func (d *childMarker) Contexts() []keymap.Context   { return nil }
func (d *childMarker) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	return false, nil
}
func (d *childMarker) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return false, nil
}
func (d *childMarker) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }
func (d *childMarker) View(env dialogs.Env, w, h int) []string       { return nil }
func (d *childMarker) Height(env dialogs.Env, w int) int             { return 0 }
func (d *childMarker) Escape() tea.Cmd                               { return d.m.returnToParent() }

// messageChild sends the composer text to the viewed child.
func (m *Model) messageChild(text string) tea.Cmd {
	cv := childView(m)
	text = strings.TrimRight(text, "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if !m.gate(string(daemonlink.GateMessaging)) {
		m.comp.SetValue(text)
		return m.unavailable("messaging a subagent", string(daemonlink.GateMessaging))
	}
	return m.sendMessage(cv.childID, "@"+cv.typ, text)
}

// sendMessage sends text to a session (session.send_message, MSG-*).
// A refusal puts the text back in the composer.
func (m *Model) sendMessage(to, label, text string) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	return async(func() func(*Model) tea.Cmd {
		var r struct {
			MessageID       string `json:"message_id"`
			Outcome         string `json:"outcome"`
			RecipientStatus string `json:"recipient_status"`
			QueuedMessages  int    `json:"queued_messages"`
		}
		err := link.Call(ctx, "session.send_message", map[string]any{
			"to_session_id": to, "text": text, "idempotency_key": newIdemKey(),
		}, &r)
		return func(m *Model) tea.Cmd {
			if err != nil {
				if m.comp.Empty() {
					m.comp.SetValue(text)
				}
				m.toasts.Show("message refused: "+refusalText(err), m.now, 6*time.Second)
				return nil
			}
			switch r.Outcome {
			case "queued":
				q := ""
				if r.QueuedMessages > 0 {
					q = " (" + itoaApp(r.QueuedMessages) + " waiting)"
				}
				m.toasts.Show("Message to "+label+" queued"+q+" · delivered at its next step", m.now, 4*time.Second)
				m.s.SetChildQueued(to, r.QueuedMessages)
			default:
				m.toasts.Show("Message sent to "+label, m.now, 3*time.Second)
			}
			return nil
		}
	})
}

// refusalText explains a send_message refusal (messaging.md reasons).
func refusalText(err error) string {
	var re *daemonlink.RPCError
	if errors.As(err, &re) {
		reason := ""
		if data, ok := re.Data.(map[string]any); ok {
			reason, _ = data["reason"].(string)
		}
		switch reason {
		case "unknown_target":
			return "no such session"
		case "ambiguous_target":
			return "several sessions match; use the session id"
		case "self":
			return "a session cannot message itself"
		case "target_archived":
			return "the session is archived"
		case "target_not_accepting", "target_stopped":
			return "the session is not accepting messages"
		case "queue_full":
			return "its message queue is full"
		}
	}
	return rpcErrText(err)
}

// ---- child approvals in the parent ----

// childDecideMsg is a decision on a child's approval.
type childDecideMsg struct {
	d       dialogs.DecideIntent
	childID string
	dialog  string
}

// childAttention opens a permission pane for each open child approval
// and toasts child questions (AGENT-10).
func childAttention(m *Model, ch state.Change) tea.Cmd {
	if !ch.Approvals && !ch.Workers && !ch.Reset {
		return nil
	}
	st := agentUI(m)
	var cmds []tea.Cmd
	link, ctx := m.o.Link, m.ctx
	for _, at := range m.s.Agents().OpenAttention() {
		key := at.ApprovalID + "|" + at.InteractionID
		if st.seen[key] {
			continue
		}
		st.seen[key] = true
		owner := m.s.Agents().Get(at.ChildID)
		label := at.ChildID
		if owner != nil {
			label = owner.TypeName() + " · " + owner.Label()
		}
		if at.Kind != "approval" || at.ApprovalID == "" {
			m.toasts.Show(clip(label, 40)+" asks a question · ↓ to open it", m.now, 6*time.Second)
			continue
		}
		id, child := at.ApprovalID, at.ChildID
		cmds = append(cmds, async(func() func(*Model) tea.Cmd {
			a, err := link.Approval(ctx, id)
			return func(m *Model) tea.Cmd {
				if err != nil || !a.Pending() {
					return nil
				}
				if a.SessionID == "" {
					a.SessionID = child
				}
				m.dlg.Push(newChildPermission(m, a, label))
				return nil
			}
		}))
	}
	return tea.Batch(cmds...)
}

type agentState struct{ seen map[string]bool }

func agentUI(m *Model) *agentState {
	if s, ok := m.Ext("tui5.agents").(*agentState); ok {
		return s
	}
	s := &agentState{seen: map[string]bool{}}
	m.SetExt("tui5.agents", s)
	return s
}

// childPermission shows a child's approval with TUI-3's permission pane,
// over a one-approval mirror of the child; decisions go to the child.
type childPermission struct {
	m     *Model
	id    string
	label string
	child *state.Session
	inner *dialogs.Permission
}

func newChildPermission(m *Model, a state.Approval, label string) *childPermission {
	child := state.New()
	child.Load(state.Snapshot{
		Session:   state.SessionInfo{ID: a.SessionID},
		Turns:     []state.Turn{{ID: a.TurnID, SessionID: a.SessionID, Status: state.TurnWaitingForApproval}},
		Approvals: []state.Approval{a},
	})
	child.SetConn(m.s.Conn())
	d := &childPermission{m: m, id: "child-" + dialogs.PermissionID(a.ID), label: label, child: child}
	d.inner = dialogs.NewPermission(d.env(m.env()), &a, dialogs.PermissionOptions{
		ClientID: m.o.Link.ClientID(), CanApprove: m.o.Role.CanApprove(), Role: string(m.o.Role),
	})
	return d
}

func (d *childPermission) env(env dialogs.Env) dialogs.Env {
	d.child.SetConn(d.m.s.Conn())
	env.Session = d.child
	return env
}

func (d *childPermission) ID() string                   { return d.id }
func (d *childPermission) Placement() dialogs.Placement { return dialogs.Pane }
func (d *childPermission) Modal() bool                  { return true }
func (d *childPermission) Contexts() []keymap.Context   { return d.inner.Contexts() }
func (d *childPermission) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	ok, cmd := d.inner.HandleAction(d.env(env), a, key)
	return ok, d.wrap(cmd)
}
func (d *childPermission) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	ok, cmd := d.inner.HandleKey(d.env(env), msg)
	return ok, d.wrap(cmd)
}

// Sync closes the pane once the parent no longer lists the request.
func (d *childPermission) Sync(env dialogs.Env, ch state.Change) tea.Cmd {
	apID := strings.TrimPrefix(d.id, "child-permission:")
	for _, at := range d.m.s.Agents().OpenAttention() {
		if at.ApprovalID == apID {
			return nil
		}
	}
	return dialogs.Close(d.id, "")
}
func (d *childPermission) Height(env dialogs.Env, w int) int { return len(d.View(env, w, 1<<20)) }
func (d *childPermission) View(env dialogs.Env, w, h int) []string {
	head := "  " + env.Theme.Render(theme.Subtle, term.TruncateWith(term.Sanitize("Subagent "+d.label+" asks:", term.Inline), w-2, env.Glyphs.Ellipsis))
	inner := d.inner.View(d.env(env), w, max(h-1, 1))
	if len(inner) == 0 {
		return []string{head}
	}
	// Keep the inner rule on top, then the subagent line.
	return append([]string{inner[0], head}, inner[1:]...)
}

// wrap redirects the inner pane's messages: decisions target the child,
// a close closes this pane.
func (d *childPermission) wrap(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	innerID := d.inner.ID()
	return func() tea.Msg {
		msg := cmd()
		switch r := msg.(type) {
		case dialogs.DecideIntent:
			return childDecideMsg{d: r, childID: d.child.ID(), dialog: d.id}
		case dialogs.CloseMsg:
			if r.ID == innerID {
				r.ID = d.id
			}
			return r
		case tea.BatchMsg:
			out := make(tea.BatchMsg, len(r))
			for i, c := range r {
				out[i] = d.wrap(c)
			}
			return out
		}
		return msg
	}
}

// childDecide decides a child's approval; a denial that stops the turn
// cancels the child's turn, never the parent's.
func (m *Model) childDecide(r childDecideMsg) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	return async(func() func(*Model) tea.Cmd {
		_, err := link.Decide(ctx, r.d.ApprovalID, daemonlink.Decision{Approve: r.d.Approve, Note: r.d.Note, Scope: r.d.Scope})
		if err == nil && r.d.CancelTurn && r.d.TurnID != "" {
			_ = link.Cancel(ctx, r.childID, r.d.TurnID)
		}
		return func(m *Model) tea.Cmd {
			var ad *daemonlink.AlreadyDecidedError
			switch {
			case errors.As(err, &ad):
				m.toasts.Show(ad.Error(), m.now, 4*time.Second)
				m.dlg.Remove(r.dialog)
			case err != nil:
				if p, ok := m.dlg.Get(r.dialog).(*childPermission); ok {
					p.inner.Failed()
				}
				m.toasts.Show("decision failed: "+err.Error(), m.now, 6*time.Second)
			default:
				m.dlg.Remove(r.dialog)
			}
			return nil
		}
	})
}
