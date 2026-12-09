package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// The agents view's notifications (HUB-17): what the hub raises when a
// listed session starts to wait for the user or ends (hub/notify.go)
// goes, as in Claude Code 2.1.337 (`NVi`), to the Notification hooks
// and then to the terminal by preferredNotifChannel. The hooks run in
// the daemon (hooks.notify) for the session that holds the view, whose
// id is the payload's session_id as the agents view's own is in Claude
// Code.

// GateAgentViewNotifications is the daemon's hooks.notify.
const GateAgentViewNotifications daemonlink.Gate = "agent_view_notifications"

func init() {
	daemonlink.RegisterGate(GateAgentViewNotifications, []string{"hooks.notify"})
}

// hubNotify sends the hub's notifications.
func (m *Model) hubNotify(notes []hub.Notification) tea.Cmd {
	if len(notes) == 0 {
		return nil
	}
	var cmds []tea.Cmd
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	hooks := sid != "" && m.gate(string(GateAgentViewNotifications)) && m.o.Role.CanSubmit()
	for _, n := range notes {
		if hooks {
			n := n
			cmds = append(cmds, func() tea.Msg {
				_ = link.Call(ctx, "hooks.notify", map[string]any{
					"session_id": sid, "notification_type": n.Type, "message": n.Message,
				}, nil)
				return nil
			})
		}
		if c := m.agentViewNotifySeq(n.Message); c != nil {
			cmds = append(cmds, c)
		}
	}
	return tea.Batch(cmds...)
}

// agentViewNotifySeq is the terminal notification of the agents view:
// the product name as the title (Claude Code: "Claude Code") and the
// message, through preferredNotifChannel.
func (m *Model) agentViewNotifySeq(body string) tea.Cmd {
	ch := m.o.TurnNotify
	if ch == "" || ch == term.NotifyNone {
		return nil
	}
	seq := term.NotifySeq(term.ResolveNotify(ch, m.getenv), "sxh", body, m.o.Term.InTmux)
	if seq == "" {
		return nil
	}
	return tea.Raw(seq)
}
