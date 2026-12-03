package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /mcp [reconnect|enable|disable <name>] (CMD-39, EXT-09). Data and
// actions: mcp.list, mcp.restart, mcp.set_enabled, mcp.approve (BE-D2,
// docs/protocol/extensions.md). The dialog follows mcp.status_changed and
// extensions.reloaded.

// mcpApproval is the mcp.approve result.
type mcpApproval struct {
	Server   string        `json:"server"`
	Approved bool          `json:"approved"`
	All      bool          `json:"all"`
	State    mcpdlg.Server `json:"state"`
}

func init() {
	commands.Register(&commands.Command{
		Name: "mcp", ArgHint: "[reconnect|enable|disable <name>]",
		Description: "Manage MCP servers",
		Gate:        string(daemonlink.GateMCP),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.mcpCommand(strings.Fields(args))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case mcpdlg.Restart, mcpdlg.SetEnabled, mcpdlg.Approve, mcpdlg.Refresh:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.mcpIntent(msg) }
		}
		return nil
	})
	// Extension state changed in sxh-daemon: open extension dialogs read their
	// list again (they watch kit.ExtRevKey).
	for _, typ := range []string{"mcp.status_changed", "extensions.reloaded"} {
		state.Register(typ, func(s *state.Session, e state.Event) state.Change {
			n, _ := s.Ext(kit.ExtRevKey).(int)
			s.SetExt(kit.ExtRevKey, n+1)
			return state.Change{Session: true}
		})
	}
}

func (m *Model) mcpDialog() *mcpdlg.Dialog {
	d, _ := m.dlg.Get(mcpdlg.ID).(*mcpdlg.Dialog)
	return d
}

func (m *Model) mcpCommand(f []string) tea.Cmd {
	const usage = "Usage: /mcp [reconnect|enable|disable <name>]"
	if len(f) == 0 {
		return extOpen(m, "mcp.list", mcpdlg.New)
	}
	if len(f) != 2 {
		m.toast(usage, 5*time.Second)
		return nil
	}
	method, params := "", map[string]any{"session_id": m.sid(), "name": f[1]}
	switch strings.ToLower(f[0]) {
	case "reconnect", "restart":
		method = "mcp.restart"
	case "enable":
		method, params["enabled"] = "mcp.set_enabled", true
	case "disable":
		method, params["enabled"] = "mcp.set_enabled", false
	default:
		m.toast(usage, 5*time.Second)
		return nil
	}
	return call(m, method, params, func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
		if err != nil {
			return m.failed(method, err)
		}
		text, ok := mcpdlg.Outcome(s)
		tok := theme.Text
		if !ok {
			tok = theme.Error
		}
		return m.Push(kit.NewNotice("notice", tok, "MCP server "+text))
	})
}

// mcpIntent runs an action chosen in the dialog; the outcome (or the
// daemon's error) is shown in the dialog, then the list is read again.
func (m *Model) mcpIntent(msg tea.Msg) tea.Cmd {
	d := m.mcpDialog()
	if d == nil {
		return nil
	}
	done := func(method string) func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
		return func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
			d := m.mcpDialog()
			if d == nil {
				if err != nil {
					return m.failed(method, err)
				}
				return nil
			}
			if err != nil {
				d.Flash(method+" failed: "+err.Error(), theme.Error)
				return nil
			}
			text, ok := mcpdlg.Outcome(s)
			tok := theme.Success
			if !ok {
				tok = theme.Error
			}
			return m.mcpReload(text, tok)
		}
	}
	base := func(name string) map[string]any { return map[string]any{"session_id": m.sid(), "name": name} }
	switch v := msg.(type) {
	case mcpdlg.Refresh:
		return m.mcpReload("", theme.Text)
	case mcpdlg.Restart:
		d.Flash("Restarting "+v.Name+"…", theme.Subtle)
		return call(m, "mcp.restart", base(v.Name), done("mcp.restart"))
	case mcpdlg.SetEnabled:
		p := base(v.Name)
		p["enabled"] = v.Enabled
		return call(m, "mcp.set_enabled", p, done("mcp.set_enabled"))
	case mcpdlg.Approve:
		p := base(v.Name)
		p["approved"] = v.Approved
		if v.All {
			p["all"] = true
		}
		return call(m, "mcp.approve", p, func(m *Model, r mcpApproval, err error) tea.Cmd {
			if err == nil && r.State.Name == "" {
				r.State.Name = v.Name
			}
			return done("mcp.approve")(m, r.State, err)
		})
	}
	return nil
}

// mcpReload reads mcp.list into the open dialog and shows flash (the
// outcome of the action that led here).
func (m *Model) mcpReload(flash string, tok theme.Token) tea.Cmd {
	return extReload[mcpdlg.List, *mcpdlg.Dialog](m, mcpdlg.ID, "mcp.list", flash, tok)
}

// extDialog is an extension dialog over one list result L.
type extDialog[L any] interface {
	dialogs.Dialog
	Baseline(v any)
	Set(l L)
	Flash(text string, tok theme.Token)
}

// extOpen reads a session's extension list and opens its dialog.
func extOpen[L any, D extDialog[L]](m *Model, method string, mk func(L) D) tea.Cmd {
	return call(m, method, map[string]any{"session_id": m.sid()}, func(m *Model, l L, err error) tea.Cmd {
		if err != nil {
			return m.failed(method, err)
		}
		d := mk(l)
		d.Baseline(m.s.Ext(kit.ExtRevKey))
		return m.Push(d)
	})
}

// extReload reads the list again into the open dialog id and shows flash
// (the outcome of the action that led here); a failed read is shown too.
func extReload[L any, D extDialog[L]](m *Model, id, method, flash string, tok theme.Token) tea.Cmd {
	return call(m, method, map[string]any{"session_id": m.sid()}, func(m *Model, l L, err error) tea.Cmd {
		d, ok := m.dlg.Get(id).(D)
		if !ok {
			return nil
		}
		if err != nil {
			d.Flash(method+" failed: "+err.Error(), theme.Error)
			return nil
		}
		d.Set(l)
		if flash != "" {
			d.Flash(flash, tok)
		}
		return nil
	})
}
