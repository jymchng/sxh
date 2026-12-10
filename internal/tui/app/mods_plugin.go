package app

// Mods (area 5): /plugin. The dim `N mods active · names` line over the
// tabs, and the Built-in tab's switches (owner decision: sxh's built-in
// features, native Go code, each can be switched off through the
// daemon).

import (
	"maps"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The daemon method that switches a built-in feature (area 3 owns it;
// requested in docs/mods/interfaces.md, "Area 5 needs").
const methodBuiltinSet = "mods.builtin_set"

// modsPluginState is what /plugin shows of the mods.
func (m *Model) modsPluginState() ([]string, map[string]bool) {
	if !m.modsOn() {
		return nil, nil
	}
	st := modsOf(m).st
	return st.Active(), maps.Clone(st.BuiltinOff)
}

// modsSyncPluginDialog refreshes an open /plugin.
func (m *Model) modsSyncPluginDialog() {
	if d, ok := m.dlg.Get(plugdlg.ID).(*plugdlg.Dialog); ok {
		d.SetMods(m.modsPluginState())
	}
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(plugdlg.ToggleBuiltin); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.modsToggleBuiltin(msg.(plugdlg.ToggleBuiltin)) }
	})
}

// modsToggleBuiltin switches a built-in feature; the daemon answers
// with the new mods.list (mods.changed follows for other clients).
func (m *Model) modsToggleBuiltin(t plugdlg.ToggleBuiltin) tea.Cmd {
	st := modsOf(m).st
	if !m.gate(gateModsBuiltins) {
		if d, ok := m.dlg.Get(plugdlg.ID).(*plugdlg.Dialog); ok {
			d.Flash("This sxh-daemon cannot switch built-in plugins off", theme.Warning)
		}
		return nil
	}
	// Show the switch at once; the answer confirms it.
	if st.BuiltinOff == nil {
		st.BuiltinOff = map[string]bool{}
	}
	if t.On {
		delete(st.BuiltinOff, t.ID)
	} else {
		st.BuiltinOff[t.ID] = true
	}
	m.modsSyncPluginDialog()
	params := map[string]any{"session_id": m.sid(), "id": t.ID, "enabled": t.On}
	return call(m, methodBuiltinSet, params, func(m *Model, _ struct{}, err error) tea.Cmd {
		if err != nil {
			if d, ok := m.dlg.Get(plugdlg.ID).(*plugdlg.Dialog); ok {
				d.Flash(err.Error(), theme.Error)
			}
		}
		return m.modsList()
	})
}

// gateModsBuiltins is the daemon feature that has mods.builtin_set.
const gateModsBuiltins = string(daemonlink.GateModsBuiltins)
