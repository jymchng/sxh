package app

// Mods (area 5): /plugin. The dim `N mods active · names` line over the
// tabs, and the Built-in tab's switches (owner decision: sxh's built-in
// features stay native Go code; each is switched by its enabledPlugins
// entry through plugin.disable / plugin.enable, area 3).

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// modsPluginState is what /plugin shows of the mods: the loaded mods,
// and the built-ins switched off (a switch just sent counts at once).
func (m *Model) modsPluginState() ([]string, map[string]bool) {
	var active []string
	if m.modsOn() {
		active = modsOf(m).st.Active()
	}
	pending := modsOf(m).builtinSent
	off := map[string]bool{}
	for _, b := range plugdlg.Builtins {
		if b.Sub {
			continue
		}
		on := m.prefs.Bool(prefs.U("enabledPlugins", b.ID), true)
		if v, ok := pending[b.ID]; ok {
			on = v
		}
		if !on {
			off[b.ID] = true
		}
	}
	return active, off
}

// modsOffState is what /plugin shows of the mods that are not running
// and of the guard's notes.
func (m *Model) modsOffState() ([]plugdlg.ModOff, map[string]string) {
	if !m.modsOn() {
		return nil, nil
	}
	st := modsOf(m).st
	var off []plugdlg.ModOff
	for _, x := range st.NotRunning() {
		off = append(off, plugdlg.ModOff{Name: x.Name, Provenance: x.Provenance, Reason: strings.Join(x.Errors, "; ")})
	}
	notes := map[string]string{}
	for _, x := range st.Mods {
		if x.Note != "" {
			notes[x.Name] = x.Note
		}
	}
	return off, notes
}

// modsSyncPluginDialog refreshes an open /plugin.
func (m *Model) modsSyncPluginDialog() {
	if d, ok := m.dlg.Get(plugdlg.ID).(*plugdlg.Dialog); ok {
		d.SetMods(m.modsPluginState())
		d.SetGuard(m.modsOn() && modsOf(m).st.Guarded())
		d.SetModsOff(m.modsOffState())
	}
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(plugdlg.ToggleBuiltin); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.modsToggleBuiltin(msg.(plugdlg.ToggleBuiltin)) }
	})
	// A settings change (the switch written, or edited elsewhere)
	// redraws the tab.
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		if m.dlg.Get(plugdlg.ID) != nil {
			m.modsSyncPluginDialog()
		}
		return nil
	})
}

// modsToggleBuiltin switches a built-in feature.
func (m *Model) modsToggleBuiltin(t plugdlg.ToggleBuiltin) tea.Cmd {
	u := modsOf(m)
	if u.builtinSent == nil {
		u.builtinSent = map[string]bool{}
	}
	u.builtinSent[t.ID] = t.On
	m.modsSyncPluginDialog()
	method := "plugin.disable"
	if t.On {
		method = "plugin.enable"
	}
	return call(m, method, m.pluginParams(t.ID, ""), func(m *Model, _ struct{}, err error) tea.Cmd {
		u := modsOf(m)
		delete(u.builtinSent, t.ID)
		if err != nil {
			if d, ok := m.dlg.Get(plugdlg.ID).(*plugdlg.Dialog); ok {
				d.Flash(err.Error(), theme.Error)
			}
		} else {
			u.pluginSwitched = true // /reload-plugins when the menu closes
		}
		if err == nil && m.prefs.Bool(prefs.U("enabledPlugins", t.ID), true) != t.On {
			// Until the settings reload says so, keep what was asked.
			u.builtinSent[t.ID] = t.On
		}
		m.modsSyncPluginDialog()
		return nil
	})
}
