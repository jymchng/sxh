package app

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Rich approval decisions, child agents' requests (PERM-18), the waiting
// signal (PERM-19) and project MCP server approval (LAUNCH-08).

const (
	extAttentionPanes = "ui.attention_panes" // approval id -> pane opened from subagent.attention
	extAttentionSeen  = "ui.attention_seen"  // attention keys already announced
	extFetching       = "ui.fetching"        // request keys being fetched
)

func extSet(s *state.Session, key string) map[string]bool {
	m, _ := s.Ext(key).(map[string]bool)
	if m == nil {
		m = map[string]bool{}
		s.SetExt(key, m)
	}
	return m
}

// decidedMsg is the outcome of a decision made with DecideExIntent on
// another session's approval.
type decidedMsg struct {
	id      string
	approve bool
	err     error
}

// decideEx sends permission.approve/deny with the BE-A fields (scope,
// then_mode, updated_input). A foreign approval (a child agent's, or one
// picked in /approvals) is decided after attaching to its session as
// approver; the attachment is dropped afterwards.
func (m *Model) decideEx(d dialogs.DecideExIntent) tea.Cmd {
	link, ctx, own := m.o.Link, m.ctx, m.s.ID()
	foreign := d.SessionID != "" && d.SessionID != own
	return func() tea.Msg {
		done := func(a state.Approval, err error) tea.Msg {
			if foreign {
				return decidedMsg{id: d.ApprovalID, approve: d.Approve, err: err}
			}
			return rpcMsg{op: "permission.decide", tag: d.ApprovalID, err: err, value: a}
		}
		if foreign {
			if err := daemonlink.AttachOnly(ctx, link, d.SessionID, daemonlink.RoleApprover); err != nil {
				return done(state.Approval{}, err)
			}
			defer func() { _ = link.Detach(ctx, d.SessionID) }()
		}
		method := "permission.deny"
		params := map[string]any{"approval_id": d.ApprovalID}
		if d.Approve {
			method = "permission.approve"
			if d.Scope != "" && d.Scope != "once" {
				params["scope"] = d.Scope
			}
			if d.ThenMode != "" {
				params["then_mode"] = d.ThenMode
			}
			if len(d.Input) > 0 {
				params["updated_input"] = d.Input
			}
		}
		if d.Note != "" {
			params["note"] = d.Note
		}
		if !d.Approve && d.Deny != "" {
			params[d.Deny] = true
		}
		var a state.Approval
		err := link.Call(ctx, method, params, &a)
		if daemonlink.IsCode(err, daemonlink.CodeConflict) {
			if got, gerr := link.Approval(ctx, d.ApprovalID); gerr == nil && !got.Pending() {
				err = &daemonlink.AlreadyDecidedError{Approval: got}
			}
		}
		return done(a, err)
	}
}

func (m *Model) foreignDecided(r decidedMsg) tea.Cmd {
	id := dialogs.PermissionID(r.id)
	if r.err != nil {
		if ad, ok := r.err.(*daemonlink.AlreadyDecidedError); ok {
			dismissed(m.s)[id] = true
			m.dlg.Remove(id)
			m.toasts.Show(ad.Error(), m.now, 4*time.Second)
			return nil
		}
		if p, ok := m.dlg.Get(id).(*dialogs.Permission); ok {
			p.Failed()
		}
		m.toasts.Show("decision failed: "+r.err.Error(), m.now, 6*time.Second)
		return nil
	}
	// Decided: the attention entry resolves later; do not reopen it.
	dismissed(m.s)[id] = true
	m.dlg.Remove(id)
	delete(extSet(m.s, extAttentionPanes), r.id)
	if r.approve {
		m.toasts.Show("Approved", m.now, 3*time.Second)
	} else {
		m.toasts.Show("Denied", m.now, 3*time.Second)
	}
	return nil
}

// agentOf names the child agent behind an attention entry.
func agentOf(s *state.Session, a state.Attention) string {
	if a.Agent != "" {
		return a.Agent
	}
	if n := state.ChildAgent(s, a.ChildSessionID); n != "" {
		return n
	}
	if a.ViaSessionID != "" {
		return state.ChildAgent(s, a.ViaSessionID)
	}
	return ""
}

// attentionApprovalMsg carries a child's approval fetched for its pane.
type attentionApprovalMsg struct {
	att state.Attention
	a   state.Approval
	err error
}

// attentionInteractionMsg carries a child's question or plan.
type attentionInteractionMsg struct {
	key string
	dto state.InteractionDTO
	err error
}

// followAttention opens panes for child requests and closes the ones
// resolved elsewhere (PERM-18).
func (m *Model) followAttention() tea.Cmd {
	pending := map[string]state.Attention{}
	for _, a := range state.PendingAttention(m.s) {
		pending[a.Key()] = a
	}
	panes := extSet(m.s, extAttentionPanes)
	for id := range panes {
		if _, ok := pending["approval:"+id]; !ok {
			delete(panes, id)
			if m.dlg.Get(dialogs.PermissionID(id)) != nil {
				m.dlg.Remove(dialogs.PermissionID(id))
				m.toasts.Show("A child agent's request was decided elsewhere", m.now, 4*time.Second)
			}
		}
	}
	seen, fetching, gone := extSet(m.s, extAttentionSeen), extSet(m.s, extFetching), dismissed(m.s)
	var cmds []tea.Cmd
	link, ctx := m.o.Link, m.ctx
	for key, a := range pending {
		if !seen[key] {
			seen[key] = true
			who := "A child agent"
			if n := agentOf(m.s, a); n != "" {
				who = "The " + n + " agent"
			}
			what := "needs approval"
			if a.Kind == "interaction" {
				what = "has a question"
			}
			m.toasts.Show(who+" "+what, m.now, 4*time.Second)
		}
		if fetching[key] {
			continue
		}
		switch {
		case a.ApprovalID != "":
			pid := dialogs.PermissionID(a.ApprovalID)
			if m.dlg.Get(pid) != nil || gone[pid] {
				continue
			}
			fetching[key] = true
			att := a
			cmds = append(cmds, func() tea.Msg {
				ap, err := link.Approval(ctx, att.ApprovalID)
				return attentionApprovalMsg{att: att, a: ap, err: err}
			})
		case a.InteractionID != "":
			if state.InteractionByID(m.s, a.InteractionID) != nil {
				continue
			}
			fetching[key] = true
			iid := a.InteractionID
			cmds = append(cmds, func() tea.Msg {
				var d state.InteractionDTO
				err := link.Call(ctx, "interaction.get", map[string]any{"interaction_id": iid}, &d)
				return attentionInteractionMsg{key: key, dto: d, err: err}
			})
		}
	}
	return tea.Batch(cmds...)
}

// waitingCount is the number of child requests and project MCP servers
// waiting (the footer pill; panes of this session speak for themselves).
func waitingCount(s *state.Session) int {
	return len(state.PendingAttention(s)) + len(state.PendingMCP(s))
}

// openMCPApprovals pushes the approval pane for each pending project MCP
// server (LAUNCH-08).
func (m *Model) openMCPApprovals() {
	if !m.gate(string(daemonlink.GateMCPApproval)) {
		return
	}
	if envx.Get("IS_DEMO") != "" {
		// Demo mode skips the start-up steps (Claude Code 2.1.346,
		// OWN-041): the servers stay unapproved; /mcp approves them.
		return
	}
	gone := dismissed(m.s)
	for _, r := range state.PendingMCP(m.s) {
		id := dialogs.MCPApprovalID(r.Name)
		if m.dlg.Get(id) != nil || gone[id] {
			continue
		}
		m.dlg.Push(dialogs.NewMCPApproval(r, m.o.Role.CanApprove(), string(m.o.Role)))
		m.comp.CloseMenu()
	}
}

// mcpDecidedMsg is mcp.approve's outcome.
type mcpDecidedMsg struct {
	d   dialogs.MCPDecisionIntent
	err error
}

func (m *Model) mcpDecide(d dialogs.MCPDecisionIntent) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		params := map[string]any{"session_id": sid, "name": d.Server, "approved": d.Approved}
		if d.All {
			params["all"] = true
		}
		return mcpDecidedMsg{d: d, err: link.Call(ctx, "mcp.approve", params, nil)}
	}
}

func (m *Model) mcpDecided(r mcpDecidedMsg) tea.Cmd {
	id := dialogs.MCPApprovalID(r.d.Server)
	if r.err != nil {
		if p, ok := m.dlg.Get(id).(*dialogs.MCPApproval); ok {
			p.Failed()
		}
		m.toasts.Show("mcp.approve failed: "+r.err.Error(), m.now, 6*time.Second)
		return nil
	}
	state.DropMCP(m.s, r.d.Server)
	m.dlg.Remove(id)
	switch {
	case r.d.All:
		m.toasts.Show("MCP servers of this project approved", m.now, 4*time.Second)
	case r.d.Approved:
		m.toasts.Show("MCP server "+r.d.Server+" approved", m.now, 4*time.Second)
	default:
		m.toasts.Show("Continuing without MCP server "+r.d.Server, m.now, 4*time.Second)
	}
	return nil
}

func init() {
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		if c, ok := msg.(dialogs.CloseMsg); ok {
			if id, ok := strings.CutPrefix(c.ID, "mcp-approval:"); ok {
				for _, r := range state.PendingMCP(m.s) {
					if r.Name == id {
						dismissed(m.s)[c.ID] = true
					}
				}
			}
		}
		m.openMCPApprovals()
		return m.followAttention()
	})

	statusline.RegisterSegment(statusline.Segment{Name: "waiting", Priority: 12, Render: func(c statusline.Ctx) (string, string) {
		if c.S == nil {
			return "", ""
		}
		n := waitingCount(c.S)
		if n == 0 {
			return "", ""
		}
		label := "1 request waiting"
		if n > 1 {
			label = strconv.Itoa(n) + " requests waiting"
		}
		return c.Theme.Render(theme.Warning, c.Glyphs.Bullet+" "+label), "· /approvals"
	}})

	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.DecideExIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.decideEx(msg.(dialogs.DecideExIntent)) }
		case decidedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.foreignDecided(msg.(decidedMsg)) }
		case dialogs.MCPDecisionIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.mcpDecide(msg.(dialogs.MCPDecisionIntent)) }
		case mcpDecidedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.mcpDecided(msg.(mcpDecidedMsg)) }
		case attentionApprovalMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(attentionApprovalMsg)
				delete(extSet(m.s, extFetching), r.att.Key())
				if r.err != nil || !r.a.Pending() {
					return nil
				}
				if _, still := pendingAttention(m.s, r.att.Key()); !still {
					return nil
				}
				a := r.a
				if a.SessionID == "" {
					a.SessionID = r.att.ChildSessionID
				}
				extSet(m.s, extAttentionPanes)[a.ID] = true
				m.dlg.Push(dialogs.NewPermission(m.env(), &a, dialogs.PermissionOptions{
					ClientID: m.o.Link.ClientID(), CanApprove: m.o.Role.CanApprove(), Role: string(m.o.Role),
					Foreign: &a, Agent: agentOf(m.s, r.att),
				}))
				m.comp.CloseMenu()
				return nil
			}
		case attentionInteractionMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(attentionInteractionMsg)
				delete(extSet(m.s, extFetching), r.key)
				if r.err != nil {
					return nil
				}
				if _, still := pendingAttention(m.s, r.key); !still {
					return nil
				}
				ch := state.SeedInteractions(m.s, []state.InteractionDTO{r.dto})
				m.openInteractions()
				return m.syncDialogs(ch)
			}
		}
		return nil
	})
}

func pendingAttention(s *state.Session, key string) (state.Attention, bool) {
	for _, a := range state.PendingAttention(s) {
		if a.Key() == key {
			return a, true
		}
	}
	return state.Attention{}, false
}
