package app

import (
	"sort"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /approvals (CMD-54, PERM-06, PERM-18): every pending approval and
// question the daemon reports, in this session, its child agents and the
// other sessions this client can observe, oldest first. Enter opens the
// request's pane and decides it in place.
func init() {
	commands.Register(&commands.Command{
		Name:        "approvals",
		Description: "Show pending approvals and questions across sessions",
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := h.(host).m
			return tea.Batch(m.Push(dialogs.NewApprovals()), m.loadApprovals())
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case approvalsMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(approvalsMsg)
				d, ok := m.dlg.Get("approvals").(*dialogs.Approvals)
				if !ok {
					return nil
				}
				if r.err != nil {
					d.SetError("permission.list failed: " + r.err.Error())
					return nil
				}
				d.SetEntries(m.pendingEntries(r))
				return nil
			}
		case dialogs.ApprovalsRefreshIntent:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.loadApprovals() }
		case dialogs.OpenPendingIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.openPending(msg.(dialogs.OpenPendingIntent).Entry) }
		}
		return nil
	})
}

// approvalsMsg carries the cross-session lists.
type approvalsMsg struct {
	approvals    []state.Approval
	interactions []state.InteractionDTO
	names        map[string]string
	err          error
}

func (m *Model) loadApprovals() tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	withInteractions := m.gate(string(daemonlink.GateInteractions))
	return func() tea.Msg {
		var r approvalsMsg
		var appr struct {
			Approvals []state.Approval `json:"approvals"`
		}
		if r.err = link.Call(ctx, "permission.list", map[string]any{"state": state.ApprovalPending}, &appr); r.err != nil {
			return r
		}
		r.approvals = appr.Approvals
		if withInteractions {
			var in struct {
				Interactions []state.InteractionDTO `json:"interactions"`
			}
			if link.Call(ctx, "interaction.list", map[string]any{"state": state.InteractionPending}, &in) == nil {
				r.interactions = in.Interactions
			}
		}
		r.names = map[string]string{}
		if list, err := link.Sessions(ctx, daemonlink.SessionFilter{}); err == nil {
			for _, s := range list {
				r.names[s.ID] = s.Name
			}
		}
		return r
	}
}

// pendingEntries merges the daemon's lists, oldest first.
func (m *Model) pendingEntries(r approvalsMsg) []dialogs.PendingEntry {
	var out []dialogs.PendingEntry
	own := m.s.ID()
	for i := range r.approvals {
		a := r.approvals[i]
		if !a.Pending() {
			continue
		}
		out = append(out, dialogs.PendingEntry{
			Approval: &a, SessionID: a.SessionID, SessionName: r.names[a.SessionID],
			Agent: state.ChildAgent(m.s, a.SessionID), Current: a.SessionID == own, CreatedAt: a.CreatedAt,
		})
	}
	for _, d := range r.interactions {
		tmp := state.New()
		state.SeedInteractions(tmp, []state.InteractionDTO{d})
		in := state.InteractionByID(tmp, d.ID)
		if in == nil || !in.Pending() {
			continue
		}
		in.SessionID = d.SessionID
		out = append(out, dialogs.PendingEntry{
			Interaction: in, SessionID: d.SessionID, SessionName: r.names[d.SessionID],
			Agent: state.ChildAgent(m.s, d.SessionID), Current: d.SessionID == own, CreatedAt: in.CreatedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// openPending brings up the pane of a request picked in /approvals.
func (m *Model) openPending(e dialogs.PendingEntry) tea.Cmd {
	m.dlg.Remove("approvals")
	switch {
	case e.Approval != nil:
		id := dialogs.PermissionID(e.Approval.ID)
		if m.dlg.Get(id) != nil {
			return nil // already on screen (this session's request)
		}
		if e.Current {
			m.openPendingApprovals()
			return nil
		}
		a := *e.Approval
		m.dlg.Push(dialogs.NewPermission(m.env(), &a, dialogs.PermissionOptions{
			ClientID: m.o.Link.ClientID(), CanApprove: m.o.Role.CanApprove(), Role: string(m.o.Role),
			Foreign: &a, Agent: e.Agent,
		}))
	case e.Interaction != nil:
		in := e.Interaction
		delete(dismissed(m.s), dialogs.PlanID(in.ID))
		delete(dismissed(m.s), dialogs.QuestionID(in.ID))
		if state.InteractionByID(m.s, in.ID) == nil {
			state.SeedInteractions(m.s, []state.InteractionDTO{{
				ID: in.ID, SessionID: in.SessionID, TurnID: in.TurnID, CallID: in.CallID, Kind: in.Kind,
				State: in.State, ItemID: in.ItemID, Payload: in.Payload, RequiredRole: in.RequiredRole,
			}})
		}
		m.openInteractions()
	}
	m.comp.CloseMenu()
	return nil
}
