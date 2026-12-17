package app

import (
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// A plugin's options dialog, as Claude Code 2.1.351 opens it (captures
// cc-2.1.351/r2-plugopts): from the /plugin menu ("Configure options",
// "Configure"), from `/plugin configure <plugin>`, and after "Enable
// plugin" when a required option has no value. plugin.options.get reads
// the options, plugin.options.set saves them (feature plugin_options).

// configureFrom is where the options dialog was opened from.
type configureFrom int

const (
	// configureMenu: the plugin's menu. Save closes the menu with the
	// record "Saved plugin options" and runs /reload-plugins; Esc goes
	// back to the menu.
	configureMenu configureFrom = iota
	// configureCommand: `/plugin configure <plugin>`. Save records "Saved
	// plugin options" and runs /reload-plugins; Esc records "Kept plugin
	// options".
	configureCommand
	// configureEnable: after the plugin was turned on in the menu. Save
	// says "✔ Turned on and configured <name>. …", Esc "Turned on the
	// plugin, skipped its options. …"; the menu stays open.
	configureEnable
)

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(plugdlg.ConfigureOptions); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd {
				v := msg.(plugdlg.ConfigureOptions)
				return m.pluginConfigure(v.Plugin.OptionID(), v.Plugin.Name, v.Servers, configureMenu, "")
			}
		}
		return nil
	})
}

// optionsErrText is the daemon's sentence of a refused plugin.options
// call (the coded error's data, else its message).
func optionsErrText(err error) string {
	var re *daemonlink.RPCError
	if errors.As(err, &re) {
		if s, ok := re.Data.(string); ok && s != "" {
			return kit.Clean(s)
		}
	}
	return rpcText(err)
}

// pluginConfigure opens the options dialog of a plugin (servers empty:
// its own options; else its MCPB servers', one after another). args are
// the /plugin arguments of configureCommand.
func (m *Model) pluginConfigure(plugin, name string, servers []string, from configureFrom, args string) tea.Cmd {
	if !m.gate("plugin_options") {
		if from == configureCommand {
			return m.record("plugin", args, `Plugin "`+kit.Clean(plugin)+`" has no options.`, recUser, noticeFallback(`Plugin "`+kit.Clean(plugin)+`" has no options.`))
		}
		return nil
	}
	server := ""
	if len(servers) > 0 {
		server = servers[0]
	}
	params := map[string]any{"session_id": m.sid(), "plugin": plugin, "server": server}
	return call(m, "plugin.options.get", params, func(m *Model, o plugdlg.Options, err error) tea.Cmd {
		user := func(text string) tea.Cmd { return m.record("plugin", args, text, recUser, noticeFallback(text)) }
		if err != nil {
			switch from {
			case configureCommand:
				return user(optionsErrText(err))
			case configureEnable:
				return nil
			}
			return m.pluginReload(optionsErrText(err), theme.Error)
		}
		if from == configureEnable && len(o.Missing) == 0 {
			return nil
		}
		if len(o.Fields) == 0 {
			if from == configureCommand {
				return user(`Plugin "` + kit.Clean(plugin) + `" has no options.`)
			}
			return nil
		}
		d := &plugdlg.Configure{Opts: o}
		if pd := m.pluginDialog(); pd != nil && from != configureCommand {
			d.Tabs = pd.HeaderTabs()
		}
		d.Save = func(values map[string]*string) tea.Cmd {
			set := map[string]any{"session_id": m.sid(), "plugin": plugin, "server": server, "values": values}
			return call(m, "plugin.options.set", set, func(m *Model, _ plugdlg.Options, err error) tea.Cmd {
				if err != nil {
					d.Err = optionsErrText(err)
					return nil
				}
				closeCmd := dialogs.Close(plugdlg.ConfigureID, "")
				if len(servers) > 1 {
					return tea.Batch(closeCmd, m.pluginConfigure(plugin, name, servers[1:], from, args))
				}
				return tea.Batch(closeCmd, m.pluginOptionsSaved(name, from, args))
			})
		}
		d.Cancel = func() tea.Cmd {
			switch from {
			case configureCommand:
				return user("Kept plugin options")
			case configureEnable:
				return m.pluginReload("Turned on the plugin, skipped its options. Applies when you close this menu.", theme.Success)
			}
			return nil
		}
		return m.Push(d)
	})
}

// pluginOptionsSaved is the outcome of a saved options dialog.
func (m *Model) pluginOptionsSaved(name string, from configureFrom, args string) tea.Cmd {
	const saved = "Saved plugin options"
	switch from {
	case configureEnable:
		modsOf(m).pluginSwitched = true // /reload-plugins when the menu closes
		return m.pluginReload("✔ Turned on and configured "+kit.Clean(name)+". Applies when you close this menu.", theme.Success)
	case configureMenu:
		// Claude Code closes the menu: "❯ /plugin" "⎿ Saved plugin
		// options", then /reload-plugins.
		command, cargs := "plugin", ""
		if o := m.takeOpener(plugdlg.ID); o != nil {
			command, cargs = o.command, o.args
		}
		modsOf(m).pluginSwitched = false
		return tea.Batch(dialogs.Close(plugdlg.ID, ""), thenCmd(m.record(command, cargs, saved, recUser, noticeFallback(saved)), m.reloadPlugins("")))
	}
	return thenCmd(m.record("plugin", args, saved, recUser, noticeFallback(saved)), m.reloadPlugins(""))
}

// thenCmd runs a, then b once a has its message (a's work, such as a
// daemon call, is done before b starts).
func thenCmd(a, b tea.Cmd) tea.Cmd {
	if a == nil {
		return b
	}
	return func() tea.Msg {
		msg := a()
		return tea.BatchMsg{func() tea.Msg { return msg }, b}
	}
}
