package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /permissions (CMD-09, PERM-13; capture tui/27): the rules the daemon
// applies to this session, by effect, with add and remove for approvers.
// The rules live in sxh-daemon (permission.rules.list/add/remove); the client
// never edits settings files (PERM-12).
func init() {
	commands.Register(&commands.Command{
		Name:        "permissions",
		Aliases:     []string{"allowed-tools"},
		Description: "Manage allow, ask and deny rules",
		Gate:        string(daemonlink.GatePermissionRules),
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := h.(host).m
			d := dialogs.NewPermissions(dialogs.PermissionsOptions{
				CanEdit: m.o.Role.CanApprove(), Role: string(m.o.Role), Workspace: m.s.Info().WorkspacePath,
				AutoMode: m.gate(string(daemonlink.GateAutoMode)),
			})
			return tea.Batch(m.Push(d), m.loadRules(), m.loadBlocked())
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case rulesMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(rulesMsg)
				d, ok := m.dlg.Get("permissions").(*dialogs.Permissions)
				if !ok {
					return nil
				}
				if r.err != nil {
					d.SetError("permission.rules.list failed: " + r.err.Error())
					return nil
				}
				d.SetRules(r.list, r.rev)
				return nil
			}
		case blockedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				if d, ok := m.dlg.Get("permissions").(*dialogs.Permissions); ok && msg.(blockedMsg).err == nil {
					d.SetBlocked(msg.(blockedMsg).list)
				}
				return nil
			}
		case ruleEditMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(ruleEditMsg)
				d, ok := m.dlg.Get("permissions").(*dialogs.Permissions)
				if r.err != nil {
					if ok {
						d.SetError(r.op + " failed: " + r.err.Error())
					}
					return nil
				}
				m.toasts.Show(r.done, m.now, 3*time.Second)
				return m.loadRules()
			}
		case dialogs.RulesRefreshIntent:
			return func(m *Model, _ tea.Msg) tea.Cmd { return tea.Batch(m.loadRules(), m.loadBlocked()) }
		case dialogs.RuleAddIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				d := msg.(dialogs.RuleAddIntent)
				params := map[string]any{"session_id": m.s.ID(), "scope": d.Scope, "tool_pattern": d.ToolPattern, "effect": d.Effect}
				if d.ResourcePattern != "" {
					params["resource_pattern"] = d.ResourcePattern
				}
				return m.ruleEdit("permission.rules.add", params, "Rule added")
			}
		case dialogs.RuleRemoveIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				return m.ruleEdit("permission.rules.remove",
					map[string]any{"session_id": m.s.ID(), "rule_id": msg.(dialogs.RuleRemoveIntent).RuleID}, "Rule removed")
			}
		}
		return nil
	})
}

type rulesMsg struct {
	list dialogs.RulesList
	rev  int64
	err  error
}

type blockedMsg struct {
	list []dialogs.BlockedEntry
	err  error
}

type ruleEditMsg struct {
	op, done string
	err      error
}

func (m *Model) loadRules() tea.Cmd {
	link, ctx, sid, rev := m.o.Link, m.ctx, m.s.ID(), state.RulesRev(m.s)
	return func() tea.Msg {
		var l dialogs.RulesList
		err := link.Call(ctx, "permission.rules.list", map[string]any{"session_id": sid}, &l)
		return rulesMsg{list: l, rev: rev, err: err}
	}
}

// loadBlocked reads the recently blocked list (PERM-14,
// permission.blocked.list) when the daemon serves it.
func (m *Model) loadBlocked() tea.Cmd {
	if !m.gate(string(daemonlink.GatePermissionBlocked)) {
		return nil
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var out struct {
			Blocked []dialogs.BlockedEntry `json:"blocked"`
		}
		err := link.Call(ctx, "permission.blocked.list", map[string]any{"session_id": sid}, &out)
		return blockedMsg{list: out.Blocked, err: err}
	}
}

func (m *Model) ruleEdit(method string, params map[string]any, done string) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	return func() tea.Msg {
		return ruleEditMsg{op: method, done: done, err: link.Call(ctx, method, params, nil)}
	}
}
