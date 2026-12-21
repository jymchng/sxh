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
	"github.com/sxh-io/sxh/internal/tui/term"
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
	// /agents is hidden in Claude Code 2.1.337 (local, isHidden): the
	// wizard is gone and the command prints where agents live. Kept as a
	// local command record, as Claude Code keeps it.
	commands.Register(&commands.Command{
		Name: "agents", Description: "(removed) Ask the model to create/manage subagents, or edit .sxh/agents/",
		Hidden: true,
		Run: func(h commands.Host, args string) tea.Cmd {
			m := h.(host).m
			return m.record("agents", args, agentsRemovedText, recUser, noticeFallback(agentsRemovedText))
		},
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
		if (slot.cv == nil && m.s.Agents().Running() == 0) || slot.polling || !m.gate(string(daemonlink.GateSessionTree)) {
			return time.Time{}
		}
		return slot.pollAt
	})
	RegisterFrameHook(func(m *Model) tea.Cmd {
		slot := feature[childSlot](m, "tui5.child")
		if slot.polling || m.now.Before(slot.pollAt) {
			return nil
		}
		if slot.cv == nil {
			if m.s.Agents().Running() == 0 {
				return nil
			}
			return m.pollMainTree()
		}
		return m.pollRootTree()
	})
	// Claude Code draws no line for the child view: the rule carries the
	// child's description and the placeholder its type (AGENT-08; live
	// 2.1.353 `──── Coordinate the kids ─`, captures
	// cc-2.1.353/agent-panel-tree). While the child runs, the footer's
	// Esc hint reads `esc to stop`.
	RegisterRuleText(func(m *Model) string {
		if cv := childView(m); cv != nil && cv.childID == m.s.ID() {
			return term.Sanitize(cv.desc, term.Inline)
		}
		return ""
	})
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

// agentsRemovedText is Claude Code 2.1.341's /agents output with sxh's
// paths ("Claude" -> "the model"). The docs line stays Claude Code's
// page: sxh reads the same agent files (live 2026-12-11).
const agentsRemovedText = "The /agents wizard has been removed.\n\n" +
	"Ask the model to create or update subagents for you (e.g. \"create a code-reviewer subagent that ...\"),\n" +
	"or edit the files directly:\n" +
	"  • .sxh/agents/          (this project)\n" +
	"  • ~/.sxh/agents/        (all projects)\n\n" +
	"Docs: https://code.claude.com/docs/en/sub-agents"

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
	// From a child's view the sibling is in the root's mirror, and an
	// agent below a child in the root's polled tree (AGENT-37).
	if ps := m.panelSession(); ps.Agents().Lookup(childID) != nil {
		c := ps.Agents().Lookup(childID)
		cv.desc, cv.typ = c.Label(), c.TypeName()
		if ps.Agents().Get(childID) != nil {
			ps.MarkChildRead(childID)
		}
	} else if c := m.s.Agents().Get(childID); c != nil {
		cv.desc, cv.typ = c.Label(), c.TypeName()
	}
	return m.switchTo(childID, func(m *Model) tea.Cmd {
		setChildView(m, cv)
		m.dlg.Push(&childMarker{m: m})
		// Claude Code cuts the name to 20 cells (Tzo).
		m.comp.SetPlaceholder("Message @" + term.Truncate(cv.typ, 20) + "…")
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
						// The viewed agent's own agents, for the panel's
						// tree (AGENT-37).
						if sub := r.Root.Subtree(m.s.ID()); sub != nil && m.s.ID() != root {
							m.s.SeedTree(*sub)
						}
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

// pollMainTree re-reads the viewed session's session.tree every
// treePollEvery while its children run: no event reaches it when they
// start agents of their own, and Claude Code's `(+N)` counts those at
// once (2.1.353, AGENT-37). A read that crossed an agent event is
// dropped (the next one is fresher).
func (m *Model) pollMainTree() tea.Cmd {
	slot := feature[childSlot](m, "tui5.child")
	if slot.cv != nil || slot.polling || !m.gate(string(daemonlink.GateSessionTree)) {
		return nil
	}
	slot.polling = true
	link, ctx, sid, seen := m.o.Link, m.ctx, m.s.ID(), m.s.LiveGen(state.LiveTree)
	return async(func() func(*Model) tea.Cmd {
		var r struct {
			Root state.TreeNode `json:"root"`
		}
		err := callInto(link, ctx, "session.tree", map[string]any{"session_id": sid}, &r)
		return func(m *Model) tea.Cmd {
			slot := feature[childSlot](m, "tui5.child")
			slot.polling = false
			slot.pollAt = m.now.Add(treePollEvery)
			if err == nil && slot.cv == nil && m.s.ID() == sid && m.s.LiveGen(state.LiveTree) == seen {
				m.s.SeedTree(r.Root)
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
// the running child (the conversation's own Esc), and the view stays. On
// a child that does not run, Esc returns to main (live 2.1.346,
// captures cc-2.1.346/esc-ctrlc-table f1, f2). A non-empty composer
// keeps its own Esc.
func (d *childMarker) Escape() (bool, tea.Cmd) {
	if !d.m.comp.Empty() || d.m.s.ActiveTurn() != nil {
		return false, nil
	}
	if len(d.m.queuedRefs()) > 0 || d.m.shellHolding() {
		return false, nil // queued prompts and a running "!" command go first
	}
	return true, d.m.returnToParent()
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
	live := m.s.LiveGen(state.LiveTree)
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
				m.s.SentQueued(to, r.MessageID, r.QueuedMessages, live)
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
