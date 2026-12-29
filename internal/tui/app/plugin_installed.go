package app

import (
	"encoding/json"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
	skillsdlg "github.com/sxh-io/sxh/internal/tui/dialogs/skills"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The /plugin Installed tab's MCP servers and skills (Claude Code
// 2.1.339): read from mcp.list and skills.list when the dialog opens and
// each time it reads plugin.list again; a server's actions call
// mcp.restart and mcp.set_enabled, and a skill's state is written at once
// to the local settings' skillOverrides (settings.update), as Claude Code
// does on Space.

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case plugdlg.LoadInstalled, plugdlg.MCPAction, plugdlg.SkillState, plugdlg.ToggleFavorite:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.pluginInstalledIntent(msg) }
		}
		return nil
	})
}

// favoritePlugins is Claude Code's list of favorites in the global state
// file (~/.sxh.json for sxh): plugin ids, "mcp:<server>" and
// "skill:<source>:<name>".
var favoritePlugins = prefs.G("favoritePlugins")

func (m *Model) pluginFavorites() []string {
	var out []string
	if raw, ok := m.prefs.Raw(favoritePlugins); ok {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func (m *Model) pluginDialog() *plugdlg.Dialog {
	d, _ := m.dlg.Get(plugdlg.ID).(*plugdlg.Dialog)
	return d
}

// pluginOpenList reads plugin.list, opens the dialog, then reads the
// servers and skills into it.
func (m *Model) pluginOpenList() tea.Cmd {
	// The list's revision before the request: a change while it is on
	// its way refreshes the dialog (a read lane may answer before it).
	rev := m.s.Ext(kit.ExtRevKey)
	return call(m, "plugin.list", map[string]any{"session_id": m.sid()}, func(m *Model, l plugdlg.List, err error) tea.Cmd {
		if err != nil {
			return m.failed("plugin.list", err)
		}
		d := plugdlg.New(l)
		d.Baseline(rev)
		return tea.Batch(m.pushExt(d), m.pluginLoadInstalled())
	})
}

// pluginLoadInstalled reads the session's MCP servers and skills into the
// open dialog (each when sxh-daemon serves it).
func (m *Model) pluginLoadInstalled() tea.Cmd {
	if d := m.pluginDialog(); d != nil {
		d.SetFavorites(m.pluginFavorites())
	}
	p := map[string]any{"session_id": m.sid()}
	var cmds []tea.Cmd
	if m.gate(string(daemonlink.GateMCP)) {
		cmds = append(cmds, call(m, "mcp.list", p, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
			if d := m.pluginDialog(); d != nil && err == nil {
				d.SetServers(l.Servers)
			}
			return nil
		}))
	}
	if m.gate(string(daemonlink.GateSkills)) {
		cmds = append(cmds, call(m, "skills.list", p, func(m *Model, l skillsdlg.SkillList, err error) tea.Cmd {
			if d := m.pluginDialog(); d != nil && err == nil {
				d.SetSkills(l.WithCommands())
			}
			return nil
		}))
	}
	return tea.Batch(cmds...)
}

func (m *Model) pluginInstalledIntent(msg tea.Msg) tea.Cmd {
	d := m.pluginDialog()
	if d == nil {
		return nil
	}
	switch v := msg.(type) {
	case plugdlg.LoadInstalled:
		return m.pluginLoadInstalled()
	case plugdlg.SkillState:
		if !m.gate(string(daemonlink.GateSettings)) {
			d.SkillSaveFailed(v.Name)
			d.Flash("Couldn't save skill settings: saving needs daemon support (settings)", theme.Error)
			return nil
		}
		params := map[string]any{"session_id": m.sid(), "scope": "local", "key": "skillOverrides." + v.Name, "op": "set", "value": v.Value}
		return call(m, "settings.update", params, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
			if err != nil {
				if d := m.pluginDialog(); d != nil {
					d.SkillSaveFailed(v.Name)
					d.Flash("Couldn't save skill settings: "+errText(err), theme.Error)
				}
				return nil
			}
			return m.pluginLoadInstalled()
		})
	case plugdlg.MCPAction:
		return m.pluginServerAction(v)
	case plugdlg.ToggleFavorite:
		return m.setPref(favoritePlugins, v.Favorites)
	}
	return nil
}

// pluginServerAction runs an action of a server's view. Reconnect and
// turning a server off or on happen in the tab; approval and sign-in open
// /mcp at the server, where they are answered.
func (m *Model) pluginServerAction(v plugdlg.MCPAction) tea.Cmd {
	base := map[string]any{"session_id": m.sid(), "name": v.Name}
	fail := func(m *Model, err error) tea.Cmd {
		if d := m.pluginDialog(); d != nil {
			d.Flash(m.o.Term.Glyphs.Cross+" "+errText(err), theme.Error)
		}
		return nil
	}
	n := kit.Clean(v.Name)
	switch a := v.Msg.(type) {
	case mcpdlg.Restart:
		return call(m, "mcp.restart", base, func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
			if err != nil {
				return fail(m, err)
			}
			d := m.pluginDialog()
			if d == nil {
				return nil
			}
			switch s.Status {
			case "connected":
				d.Flash("Reconnected to "+n+".", theme.Success)
			case "needs_auth":
				d.Flash(n+" requires authentication. Use the 'Authenticate' option.", theme.Warning)
			default:
				d.Flash(m.o.Term.Glyphs.Cross+" Couldn't reconnect to "+n, theme.Error)
			}
			return m.pluginLoadInstalled()
		})
	case mcpdlg.SetEnabled:
		base["enabled"] = a.Enabled
		return call(m, "mcp.set_enabled", base, func(m *Model, _ mcpdlg.Server, err error) tea.Cmd {
			if err != nil {
				return fail(m, err)
			}
			if d := m.pluginDialog(); d != nil && d.Opened() != "" {
				d.ShowServers(m.env(), v.Name)
			}
			return m.pluginLoadInstalled()
		})
	}
	// Approve, Authenticate, ClearAuth: the /mcp panel at the server.
	msg := v.Msg
	rev := m.s.Ext(kit.ExtRevKey)
	return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
		if err != nil {
			return m.failed("mcp.list", err)
		}
		d := mcpdlg.New(l)
		d.Baseline(rev)
		d.Open(v.Name)
		return tea.Batch(m.pushExt(d), func() tea.Msg { return msg })
	})
}
