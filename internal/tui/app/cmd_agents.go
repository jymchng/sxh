package app

import (
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// Subagent glue (AGENT-*): /agents, the view of a child's transcript
// (what the user types there is user input to the child, a turn.submit on
// the child session, per AGENT-08, MSG-17 and agents.md; the panel's
// `main` row returns to the parent, as in Claude Code, and /back too).
// Child approvals and questions
// are TUI-3's (approvals.go, followAttention). /msg sends agent messages.

// childViewState marks the conversation view as a child's transcript.
type childViewState struct {
	childID, parentID, parentTitle, desc, typ string
}

// childSlot holds the child view state (feature[T]; nil: not a child)
// and the poll of the root's tree that keeps the panel fresh while a
// child is viewed (the root's mirror is parked and not streamed).
type childSlot struct {
	cv      *childViewState
	pollAt  time.Time // next root tree poll (zero: due now)
	polling bool
}

// errSkipped marks a call that was not made.
var errSkipped = errors.New("skipped")

// treePollEvery is the root tree refresh cadence while a child is viewed.
const treePollEvery = time.Second

func childView(m *Model) *childViewState { return feature[childSlot](m, "tui5.child").cv }

func setChildView(m *Model, cv *childViewState) {
	slot := feature[childSlot](m, "tui5.child")
	slot.cv, slot.pollAt = cv, time.Time{}
}

func init() {
	commands.Register(&commands.Command{
		Name: "agents", Description: "Show subagents and agent definitions",
		Gate: string(daemonlink.GateSubAgents),
		Run:  func(h commands.Host, args string) tea.Cmd { return h.(host).m.openAgents() },
	})
	commands.Register(&commands.Command{
		Name: "subtask", ArgHint: "<task>", Description: "Send a subagent off with your full context; its result comes back here",
		Planned: true,
		// BE-E2 starts subagents only from the task tool.
		Requires: "needs an sxh-daemon method to start subagents",
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.TaskViewAgentIntent:
		default:
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			r := msg.(dialogs.TaskViewAgentIntent)
			m.dlg.Remove(dialogs.TasksID)
			m.dlg.Remove(dialogs.AgentsID)
			view := m.viewChild(r.ChildID)
			if !r.Foreground || !m.gate(string(daemonlink.GateAgentForeground)) || !m.o.Role.CanSubmit() {
				return view
			}
			if a := m.s.Agents().Get(r.ChildID); a == nil || !a.Background {
				return view
			}
			// AGENT-07 `f`: a running background child is brought to the
			// foreground of every client of its parent.
			link, ctx := m.o.Link, m.ctx
			fg := async(func() func(*Model) tea.Cmd {
				var res struct {
					Moved bool `json:"moved"`
				}
				err := callInto(link, ctx, "agent.foreground", map[string]any{"session_id": r.ChildID}, &res)
				return func(m *Model) tea.Cmd {
					if err != nil {
						m.toasts.Show("could not bring the agent to the foreground: "+rpcErrText(err), m.now, 5*time.Second)
					}
					return nil
				}
			})
			return tea.Batch(view, fg)
		}
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		slot := feature[childSlot](m, "tui5.child")
		if slot.cv == nil || slot.polling || !m.gate(string(daemonlink.GateSessionTree)) {
			return time.Time{}
		}
		return slot.pollAt
	})
	RegisterFrameHook(func(m *Model) tea.Cmd {
		slot := feature[childSlot](m, "tui5.child")
		if slot.cv == nil || slot.polling || m.now.Before(slot.pollAt) {
			return nil
		}
		return m.pollRootTree()
	})
	// Claude Code draws no line for the child view: the rule carries the
	// child's description and the placeholder its type (AGENT-08). While
	// the child runs, the footer's Esc hint reads `esc to stop`.
	RegisterStatusValue(statusline.ValInterruptVerb, func(m *Model) string {
		if childView(m) != nil {
			return "stop"
		}
		return ""
	})
	commands.Register(&commands.Command{
		Name: "back", Description: "Return from a subagent's view to its parent",
		// Only meaningful in a child's view: kept out of the slash menu.
		Hidden: true,
		Run: func(h commands.Host, args string) tea.Cmd {
			m := h.(host).m
			if childView(m) == nil {
				m.toasts.Show("/back works in a subagent's view", m.now, 3*time.Second)
				return nil
			}
			return m.returnToParent()
		},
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
func (m *Model) viewChild(childID string) tea.Cmd { return m.openChild(childID, false) }

// viewChildFocused shows a child from the agent panel: the focus stays in
// the panel, on the child's row (AGENT-07).
func (m *Model) viewChildFocused(childID string) tea.Cmd { return m.openChild(childID, true) }

func (m *Model) openChild(childID string, keepFocus bool) tea.Cmd {
	if cv := childView(m); cv != nil && cv.childID == childID {
		return nil
	}
	cv := &childViewState{childID: childID, parentID: m.s.ID(), parentTitle: sessionTitle(m.s), typ: "general-purpose"}
	if prev := childView(m); prev != nil {
		cv.parentID, cv.parentTitle = prev.parentID, prev.parentTitle
	}
	// From a child's view the sibling is in the root's mirror.
	if ps := m.panelSession(); ps.Agents().Get(childID) != nil {
		c := ps.Agents().Get(childID)
		cv.desc, cv.typ = c.Label(), c.TypeName()
		ps.MarkChildRead(childID)
	}
	return m.switchTo(childID, func(m *Model) tea.Cmd {
		setChildView(m, cv)
		m.dlg.Push(&childMarker{m: m})
		m.comp.SetPlaceholder("Message @" + cv.typ + "…")
		if keepFocus {
			m.refocusPanel(childID)
		}
		return m.pollRootTree()
	})
}

// returnToParent leaves a child's view.
func (m *Model) returnToParent() tea.Cmd { return m.leaveChild(false) }

// returnToParentFocused is Enter on `main` in the agent panel: the focus
// stays in the panel, on `main`.
func (m *Model) returnToParentFocused() tea.Cmd { return m.leaveChild(true) }

func (m *Model) leaveChild(keepFocus bool) tea.Cmd {
	cv := childView(m)
	if cv == nil {
		return nil
	}
	return m.switchTo(cv.parentID, func(m *Model) tea.Cmd {
		setChildView(m, nil)
		if keepFocus {
			m.refocusPanel("")
		}
		return refreshTree(m)
	})
}

// pollRootTree reads the root's session.tree into its parked mirror while
// a child is viewed, so the panel shows its siblings' live state (no
// attachment needed: agents.md §3). The deadline and frame hooks below
// repeat it every treePollEvery.
func (m *Model) pollRootTree() tea.Cmd {
	cv := childView(m)
	slot := feature[childSlot](m, "tui5.child")
	if cv == nil || slot.polling || !m.gate(string(daemonlink.GateSessionTree)) {
		return nil
	}
	slot.polling = true
	link, ctx, root := m.o.Link, m.ctx, cv.parentID
	// The root's shells and monitors too: the footer's pill counts them
	// in the child's view (Claude Code keeps main's pill there), and the
	// parked root gets no events.
	procs, mons := m.gate(string(daemonlink.GateProcesses)), m.gate(string(daemonlink.GateMonitors))
	return async(func() func(*Model) tea.Cmd {
		var r struct {
			Root state.TreeNode `json:"root"`
		}
		var bg struct {
			Processes []state.Process `json:"processes"`
			Monitors  []state.Monitor `json:"monitors"`
		}
		err := callInto(link, ctx, "session.tree", map[string]any{"session_id": root}, &r)
		var perr, merr error = errSkipped, errSkipped
		if procs {
			perr = callInto(link, ctx, "process.list", map[string]any{"session_id": root}, &bg)
		}
		if mons {
			merr = callInto(link, ctx, "monitor.list", map[string]any{"session_id": root}, &bg)
		}
		return func(m *Model) tea.Cmd {
			slot := feature[childSlot](m, "tui5.child")
			slot.polling = false
			slot.pollAt = m.now.Add(treePollEvery)
			if cv := childView(m); cv != nil && cv.parentID == root {
				if p := hubUI(m).parked[root]; p != nil {
					if err == nil {
						p.s.SeedTree(r.Root)
					}
					if perr == nil {
						p.s.SeedProcesses(bg.Processes)
					}
					if merr == nil {
						p.s.SeedMonitors(bg.Monitors)
					}
				}
			}
			return m.arm()
		}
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

// Escape in a child's view is Claude Code's `esc to stop`: it interrupts
// the running child (the conversation's own Esc) and otherwise does
// nothing; it never leaves the view (the way back is the panel's `main`).
// A non-empty composer keeps its own Esc.
func (d *childMarker) Escape() (bool, tea.Cmd) {
	if !d.m.comp.Empty() || d.m.s.ActiveTurn() != nil {
		return false, nil
	}
	return true, nil
}

// sendMessage sends text to a session (session.send_message, MSG-*).
// A refusal puts the text back in the composer.
func (m *Model) sendMessage(to, label, text string) tea.Cmd {
	link, ctx, own := m.o.Link, m.ctx, m.s.ID()
	// A client relay needs controller on the recipient (messaging.md
	// 3.1). Our subagents inherit our attachment (agents.md 3.3); any
	// other session is attached to for the call.
	if m.s.Agents().Get(to) != nil {
		own = to
	}
	return async(func() func(*Model) tea.Cmd {
		var r struct {
			MessageID       string `json:"message_id"`
			Outcome         string `json:"outcome"`
			RecipientStatus string `json:"recipient_status"`
			QueuedMessages  int    `json:"queued_messages"`
		}
		err := asAttached(ctx, link, own, to, daemonlink.RoleController, func() error {
			return link.Call(ctx, "session.send_message", map[string]any{
				"to_session_id": to, "text": text, "idempotency_key": newIdemKey(),
			}, &r)
		})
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

// refusalText explains a SendMessage refusal (messaging.md reasons).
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
