package app

import (
	"errors"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"path/filepath"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /plugin and /reload-plugins (CMD-38, EXT-14, EXT-16, EXT-17) as
// Claude Code 2.1.337: /plugin [help|list [--enabled|--disabled]|
// manage [plugin]|enable <plugin>|disable <plugin>|configure <plugin>|
// uninstall <plugin>|validate <path>]; anything else opens the dialog.
// Data and actions: plugin.list, plugin.enable (with the reviewed
// digest), plugin.disable, plugin.uninstall, plugin.validate,
// extensions.reload (BE-D2). sxh-daemon has no marketplace.

func init() {
	commands.Register(&commands.Command{
		Name: "plugin", Aliases: []string{"plugins", "marketplace"},
		Description: "Manage sxh plugins",
		Gate:        string(daemonlink.GatePlugins),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.pluginCommand(strings.TrimSpace(args))
		},
	})
	commands.Register(&commands.Command{
		Name:        "reload-plugins",
		ArgHint:     "[--force]",
		Description: "Activate pending plugin changes in the current session",
		Gate:        string(daemonlink.GateReload),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.reloadPlugins(args)
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case plugdlg.Enable, plugdlg.Disable, plugdlg.Uninstall, plugdlg.Refresh,
			plugdlg.Install, plugdlg.AddMarketplace, plugdlg.UpdateMarketplace, plugdlg.RemoveMarketplace:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.pluginIntent(msg) }
		}
		return nil
	})
}

// Claude Code keeps "❯ /plugin" with no output when its dialog closes
// (a user record of "(no content)") (docs/cc-parity/local-command-records.md).
//
// A plugin or built-in switched on or off in the dialog applies when it
// closes: Claude Code then runs /reload-plugins by itself, so the
// transcript reads "❯ /plugin", "❯ /reload-plugins", "⎿ Reloaded: …"
// (docs/mods/live-captures.md §1.5, capture 32-after-disable).
func init() {
	recordOnClose(plugdlg.ID, func(*Model, *dialogOpener, string) (string, recOpts, bool) { return "", recUser, true })
	record := closeRecorders[plugdlg.ID]
	closeRecorders[plugdlg.ID] = func(m *Model, toast string) tea.Cmd {
		cmd := record(m, toast)
		u := modsOf(m)
		if !u.pluginSwitched {
			return cmd
		}
		u.pluginSwitched = false
		return tea.Sequence(cmd, m.reloadPlugins(""))
	}
}

// pluginSwitchText is Claude Code's line in /plugin after a switch
// (capture 31-plugin-probe-disabled).
func pluginSwitchText(name string, on bool) string {
	if on {
		return "Turned on " + kit.Clean(name) + ". Applies when you close this menu."
	}
	return "Turned off " + kit.Clean(name) + ". Applies when you close this menu."
}

// pluginHelp is Claude Code's `/plugin help`, keeping the lines of the
// subcommands sxh has (no install, stats, directory, marketplace or tag:
// sxh-daemon has no marketplace).
const pluginHelp = `Plugin commands

Management:
 /plugin list [--enabled|--disabled] - List installed plugins
 /plugin manage [plugin] - Manage installed plugins
 /plugin enable <plugin> - Turn on a plugin
 /plugin disable <plugin> - Turn off a plugin
 /plugin configure <plugin> - Set plugin options
 /plugin uninstall <plugin> - Uninstall a plugin

Validation:
 /plugin validate <path> - Validate a manifest file or directory

Other:
 /plugin - Open the plugin menu
 /plugin help - Show this help
 /plugins - Same as /plugin`

// pluginValidateUsage is Claude Code's `/plugin validate` usage, limited
// to what sxh-daemon validates (a plugin directory).
const pluginValidateUsage = `Usage: /plugin validate <path>

Validate a plugin directory: its plugin.json manifest and the
commands, skills, agents, hooks and MCP servers in it.

Examples:
  /plugin validate .sxh/plugins/my-plugin
  /plugin validate /path/to/plugin-directory`

func (m *Model) pluginReload(flash string, tok theme.Token) tea.Cmd {
	return tea.Batch(extReload[plugdlg.List, *plugdlg.Dialog](m, plugdlg.ID, "plugin.list", flash, tok), m.pluginLoadInstalled())
}

func (m *Model) pluginParams(name, scope string) map[string]any {
	return map[string]any{"name": name, "scope": scope, "session_id": m.sid()}
}

// pluginOpen opens the dialog; then (when set) runs on it.
func (m *Model) pluginOpen(args string, l plugdlg.List, rev any, then func(d *plugdlg.Dialog) tea.Cmd) tea.Cmd {
	m.openedBy(plugdlg.ID, "plugin", args)
	d := plugdlg.New(l)
	d.OpenedBy(m.now)              // Enter held after /plugin does nothing (D353-48)
	d.SetMods(m.modsPluginState()) // mods: "N mods active", Built-in switches
	d.SetGuard(m.modsOn() && modsOf(m).st.Guarded())
	d.SetModsOff(m.modsOffState())
	d.Baseline(rev)
	cmd := tea.Batch(m.pushExt(d), m.pluginLoadInstalled())
	if then != nil {
		return tea.Batch(cmd, then(d))
	}
	return cmd
}

func (m *Model) pluginCommand(args string) tea.Cmd {
	user := func(text string) tea.Cmd {
		return m.record("plugin", args, text, recUser, noticeFallback(text))
	}
	fields := strings.Fields(args)
	verb, arg := "", ""
	if len(fields) > 0 {
		verb = strings.ToLower(fields[0])
	}
	if len(fields) > 1 {
		arg = fields[1]
	}
	withList := func(then func(m *Model, l plugdlg.List, rev any) tea.Cmd) tea.Cmd {
		rev := m.s.Ext(kit.ExtRevKey) // the list's revision: before the request
		return call(m, "plugin.list", map[string]any{"session_id": m.sid()}, func(m *Model, l plugdlg.List, err error) tea.Cmd {
			if err != nil {
				return m.recordFailed("plugin", args, "plugin.list", err)
			}
			return then(m, l, rev)
		})
	}
	said := func(m *Model, res struct {
		Message string `json:"message"`
	}, err error) tea.Cmd {
		if err != nil {
			return user(rpcText(err))
		}
		return user(res.Message)
	}
	switch verb {
	case "install", "i":
		if arg == "" || !m.gate("plugin_marketplaces") {
			break // the dialog (Discover)
		}
		p := map[string]any{"session_id": m.sid(), "plugin": arg}
		if m.gate("plugin_typed_install") {
			// The person typed the plugin's name (OWN-120: what a
			// session under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG marks).
			p["typed"] = true
		}
		for i, f := range fields {
			if (f == "--scope" || f == "-s") && i+1 < len(fields) {
				p["scope"] = fields[i+1]
			}
		}
		return call(m, "plugin.install", p, said)
	case "update":
		if arg == "" || !m.gate("plugin_marketplaces") {
			break
		}
		return call(m, "plugin.update", map[string]any{"session_id": m.sid(), "plugin": arg}, said)
	case "marketplace", "market":
		if !m.gate("plugin_marketplaces") || len(fields) < 2 {
			break // the dialog
		}
		rest := strings.TrimSpace(strings.Join(fields[2:], " "))
		switch strings.ToLower(fields[1]) {
		case "add":
			if rest != "" {
				return call(m, "plugin.marketplace.add", map[string]any{"session_id": m.sid(), "source": rest}, said)
			}
		case "remove", "rm":
			if rest != "" {
				return call(m, "plugin.marketplace.remove", map[string]any{"session_id": m.sid(), "name": rest}, said)
			}
		case "update":
			return call(m, "plugin.marketplace.update", map[string]any{"session_id": m.sid(), "name": rest}, said)
		}
	}
	switch verb {
	case "help", "--help", "-h":
		return m.record("plugin", args, pluginHelp, recDisplayOnly, noticeFallback(pluginHelp))
	case "list", "ls":
		filter := ""
		for _, f := range fields[1:] {
			if f == "--enabled" || f == "--disabled" {
				filter = strings.TrimPrefix(f, "--")
				break
			}
		}
		return withList(func(m *Model, l plugdlg.List, rev any) tea.Cmd { return user(pluginListText(l, filter)) })
	case "validate":
		path := strings.TrimSpace(strings.Join(fields[1:], " "))
		if path == "" {
			return user(pluginValidateUsage)
		}
		if !filepath.IsAbs(path) {
			// sxh-daemon wants an absolute path of its host: relative paths are
			// taken from the session's workspace.
			path = filepath.Join(m.s.Info().WorkspacePath, path)
		}
		return call(m, "plugin.validate", map[string]any{"path": path}, func(m *Model, v plugdlg.Validation, err error) tea.Cmd {
			if err != nil {
				return user("✗ " + err.Error())
			}
			if v.Path == "" {
				v.Path = path
			}
			return user(pluginValidateText(v))
		})
	case "enable", "disable", "uninstall", "manage", "configure", "config":
		if arg == "" {
			return withList(func(m *Model, l plugdlg.List, rev any) tea.Cmd { return m.pluginOpen(args, l, rev, nil) })
		}
		return withList(func(m *Model, l plugdlg.List, rev any) tea.Cmd {
			p, ok := l.Find(arg, "")
			if !ok {
				return user(`Plugin "` + kit.Clean(arg) + `" isn't installed in this project`)
			}
			switch verb {
			case "configure", "config":
				// Claude Code 2.1.351: the plugin's userConfig options
				// (its MCPB servers' are set from the menu).
				if !p.Options {
					return user(`Plugin "` + kit.Clean(arg) + `" has no options.`)
				}
				return m.pluginConfigure(p.OptionID(), p.Name, nil, configureCommand, args)
			case "enable":
				if p.Policy == "blocked" {
					return user(`Plugin "` + kit.Clean(p.Name) + `" is blocked by your organization's policy and cannot be enabled`)
				}
				return m.pluginOpen(args, l, rev, func(d *plugdlg.Dialog) tea.Cmd {
					if p.Status == "enabled" {
						d.Show(p.Name, p.Scope)
						d.Flash("Plugin "+kit.Clean(p.Name)+" is already enabled", theme.Subtle)
						return nil
					}
					d.Review(p)
					return nil
				})
			case "disable":
				return m.pluginOpen(args, l, rev, func(d *plugdlg.Dialog) tea.Cmd {
					d.Show(p.Name, p.Scope)
					if p.Status == "disabled" {
						d.Flash("Plugin "+kit.Clean(p.Name)+" is already disabled", theme.Subtle)
						return nil
					}
					return m.pluginIntent(plugdlg.Disable{Name: p.Name, Scope: p.Scope})
				})
			case "uninstall":
				return m.pluginOpen(args, l, rev, func(d *plugdlg.Dialog) tea.Cmd { d.AskUninstall(p); return nil })
			}
			return m.pluginOpen(args, l, rev, func(d *plugdlg.Dialog) tea.Cmd { d.Show(p.Name, p.Scope); return nil })
		})
	}
	// No argument, or one sxh has no use for (install, marketplace,
	// stats, directory, tag, anything else): the dialog, as Claude Code
	// opens its menu.
	m.openedBy(plugdlg.ID, "plugin", args)
	return m.pluginOpenList()
}

// pluginListText is Claude Code's `/plugin list`: "Installed plugins:"
// then "  • name (version, scope) ✓ on".
func pluginListText(l plugdlg.List, filter string) string {
	if len(l.Plugins) == 0 {
		return "No plugins installed yet. Add one with /plugin install."
	}
	ps := append([]plugdlg.Plugin(nil), l.Plugins...)
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].Name < ps[j].Name })
	lines := []string{"Installed plugins:"}
	for _, p := range ps {
		on := p.Status == "enabled"
		if filter != "" && (filter == "enabled") != on {
			continue
		}
		meta := kit.Clean(p.Scope)
		if p.Version != "" {
			meta = kit.Clean(p.Version) + ", " + meta
		}
		lines = append(lines, "  • "+kit.Clean(p.Name)+" ("+meta+") "+plugdlg.ListStatus(p))
	}
	if len(lines) == 1 {
		return "No " + filter + " plugins."
	}
	return strings.Join(lines, "\n")
}

// pluginValidateText is Claude Code's validation report: what was
// checked, "Found N errors:" / "Found N warnings:" with "  ❯ " items,
// what the plugin provides and runs, then "✓ Validation passed" (" with
// warnings") or "✗ Validation failed".
func pluginValidateText(v plugdlg.Validation) string {
	if v.Text != "" {
		// Claude Code 2.1.353's session report, made by the daemon
		// (plugincli.SessionValidationText).
		lines := strings.Split(v.Text, "\n")
		for i, l := range lines {
			lines[i] = kit.Clean(l)
		}
		return strings.Join(lines, "\n")
	}
	item := func(s string) string { return "  ❯ " + kit.Clean(s) }
	lines := []string{"Validating plugin manifest: " + filepath.Join(kit.Clean(v.Path), "plugin.json"), ""}
	for _, sec := range []struct {
		noun string
		list plugdlg.Texts
	}{{"error", v.Errors}, {"warning", v.Warnings}} {
		if len(sec.list) == 0 {
			continue
		}
		lines = append(lines, "Found "+kit.Plural(len(sec.list), sec.noun)+":", "")
		for _, x := range sec.list {
			lines = append(lines, item(x))
		}
		lines = append(lines, "")
	}
	if len(v.Components) > 0 {
		lines = append(lines, "Provides:", "")
		for _, c := range v.Components {
			lines = append(lines, item(strings.ReplaceAll(c.Kind, "_", " ")+" "+c.Name))
		}
		lines = append(lines, "")
	}
	if len(v.Executables) > 0 {
		lines = append(lines, "Runs:", "")
		for _, x := range v.Executables {
			lines = append(lines, item(x))
		}
		lines = append(lines, "")
	}
	if len(v.Hosts) > 0 || len(v.UndeclaredHosts) > 0 {
		lines = append(lines, "Network hosts:", "")
		for _, h := range v.Hosts {
			lines = append(lines, item(h.Host))
		}
		for _, h := range v.UndeclaredHosts {
			lines = append(lines, item(h+" (not declared)"))
		}
		lines = append(lines, "")
	}
	switch {
	case !v.Valid:
		lines = append(lines, "✗ Validation failed")
	case len(v.Warnings) > 0:
		lines = append(lines, "✓ Validation passed with warnings")
	default:
		lines = append(lines, "✓ Validation passed")
	}
	return strings.Join(lines, "\n")
}

// pluginIntent runs an action chosen in the dialog and shows its outcome
// there; the list is read again either way (a refused enable usually
// means the files changed, so the new digest must be reviewed).
func (m *Model) pluginIntent(msg tea.Msg) tea.Cmd {
	if _, ok := m.dlg.Get(plugdlg.ID).(*plugdlg.Dialog); !ok {
		return nil
	}
	done := func(method, okText string) func(m *Model, p plugdlg.Plugin, err error) tea.Cmd {
		return func(m *Model, p plugdlg.Plugin, err error) tea.Cmd {
			if err != nil {
				if reason := policyReason(err); reason != "" {
					return m.pluginReload("Not enabled: "+reason, theme.Error)
				}
				return m.pluginReload(method+" failed: "+err.Error(), theme.Error)
			}
			modsOf(m).pluginSwitched = true // /reload-plugins when the menu closes
			return m.pluginReload(okText, theme.Success)
		}
	}
	// The marketplace calls answer with Claude Code's line for the
	// outcome (message).
	said := func(method string) func(m *Model, res struct {
		Message string `json:"message"`
	}, err error) tea.Cmd {
		return func(m *Model, res struct {
			Message string `json:"message"`
		}, err error) tea.Cmd {
			if err != nil {
				return m.pluginReload(rpcText(err), theme.Error)
			}
			return m.pluginReload(res.Message, theme.Success)
		}
	}
	switch v := msg.(type) {
	case plugdlg.Install:
		return m.pluginInstall(v.IDs, v.Scope)
	case plugdlg.AddMarketplace:
		// Claude Code's "Add marketplace" field.
		return m.Push(&kit.Input{
			InputID: "plugin-marketplace-add", Heading: "Add marketplace", Caption: "Marketplace source",
			Placeholder: "owner/repo",
			Help: []string{
				"  GitHub:  owner/repo",
				"  SSH:     git@github.com:owner/repo.git",
				"  URL:     https://example.com/marketplace.json",
				"  Folder:  ./path/to/marketplace",
			},
			Hint: "enter to add · esc to cancel",
			Submit: func(value string) tea.Cmd {
				return call(m, "plugin.marketplace.add", map[string]any{"session_id": m.sid(), "source": strings.TrimSpace(value)}, said("plugin.marketplace.add"))
			},
		})
	case plugdlg.UpdateMarketplace:
		return call(m, "plugin.marketplace.update", map[string]any{"session_id": m.sid(), "name": v.Name}, said("plugin.marketplace.update"))
	case plugdlg.SetAutoUpdate:
		// The Marketplaces switch "Turn on auto-update" / "Turn off
		// auto-update": the dialog already shows the new state.
		return call(m, "plugin.marketplace.update", map[string]any{"session_id": m.sid(), "name": v.Name, "auto_update": v.On}, func(m *Model, _ struct{}, err error) tea.Cmd {
			if err != nil {
				return m.pluginReload(rpcText(err), theme.Error)
			}
			return nil
		})
	case plugdlg.RemoveMarketplace:
		return call(m, "plugin.marketplace.remove", map[string]any{"session_id": m.sid(), "name": v.Name}, said("plugin.marketplace.remove"))
	case plugdlg.Refresh:
		return m.pluginReload("", theme.Text)
	case plugdlg.Enable:
		p := m.pluginParams(v.Name, v.Scope)
		p["digest"] = v.Digest
		enabled := done("plugin.enable", pluginSwitchText(v.Name, true))
		return call(m, "plugin.enable", p, func(m *Model, pl plugdlg.Plugin, err error) tea.Cmd {
			cmd := enabled(m, pl, err)
			if err != nil {
				return cmd
			}
			// Claude Code 2.1.351 asks for the options a required one
			// of which has no value (capture tui-optp-enable-prompt).
			return tea.Batch(cmd, m.pluginConfigure(v.Name, v.Name, nil, configureEnable, ""))
		})
	case plugdlg.Disable:
		return call(m, "plugin.disable", m.pluginParams(v.Name, v.Scope), done("plugin.disable", pluginSwitchText(v.Name, false)))
	case plugdlg.Uninstall:
		return call(m, "plugin.uninstall", m.pluginParams(v.Name, v.Scope), func(m *Model, res map[string]any, err error) tea.Cmd {
			if err != nil {
				return m.pluginReload("plugin.uninstall failed: "+err.Error(), theme.Error)
			}
			text := "Successfully uninstalled plugin: " + kit.Clean(v.Name) + " (scope: " + kit.Clean(v.Scope) + ")"
			// The data folder that could not be deleted (Claude Code
			// 2.1.346: "Its data folder could not be deleted (…)").
			if w, _ := res["warning"].(string); w != "" {
				return m.pluginReload(text+". "+kit.Clean(w), theme.Warning)
			}
			return m.pluginReload(text, theme.Success)
		})
	}
	return nil
}

// rpcText is a daemon error's own sentence.
func rpcText(err error) string {
	var re *daemonlink.RPCError
	if errors.As(err, &re) && re.Message != "" {
		return kit.Clean(re.Message)
	}
	return err.Error()
}

// pluginInstall installs marketplace plugins one after another
// (plugin.install); the dialog closes on Claude Code's record,
// "✓ Installed <name>. Plugin is now active.", or stays open with the
// daemon's refusal.
func (m *Model) pluginInstall(ids []string, scope string) tea.Cmd {
	if len(ids) == 0 {
		return nil
	}
	var done, notes []string
	var step func(i int) tea.Cmd
	step = func(i int) tea.Cmd {
		if i == len(ids) {
			// Claude Code 2.1.339 (captured) closes the dialog with the
			// record "❯ /plugin" / "⎿  ✓ Installed alpha. Plugin is now
			// active."; 2.1.353 puts the install's note before the last
			// sentence (captures/cc-2.1.353/plugin-lfs: "✓ Installed lq.
			// Note: "lq" came with Git LFS pointers in place of some
			// files. If it doesn't work, ask its author to move them out
			// of Git LFS. Plugin is now active.").
			text := "✓ Installed " + strings.Join(done, ", ") + ". "
			for _, n := range notes {
				text += strings.TrimSuffix(n, ".") + ". "
			}
			if len(done) > 1 {
				text += "Plugins are now active."
			} else {
				text += "Plugin is now active."
			}
			opener := m.takeOpener(plugdlg.ID)
			closeCmd := dialogs.Close(plugdlg.ID, "")
			if opener == nil {
				return tea.Batch(closeCmd, noticeFallback(text)(m))
			}
			return tea.Batch(closeCmd, m.record(opener.command, opener.args, text, recUser, noticeFallback(text)))
		}
		return call(m, "plugin.install", map[string]any{"session_id": m.sid(), "plugin": ids[i], "scope": scope}, func(m *Model, res struct {
			Message string `json:"message"`
		}, err error) tea.Cmd {
			if err != nil {
				return m.pluginReload(rpcText(err), theme.Error)
			}
			name, _, _ := strings.Cut(ids[i], "@")
			done = append(done, kit.Clean(name))
			// The install line's note (Git LFS pointers) follows
			// ". Note: " on its first line.
			first, _, _ := strings.Cut(res.Message, "\n")
			if _, note, ok := strings.Cut(first, ". Note: "); ok {
				notes = append(notes, kit.Clean("Note: "+note))
			}
			return step(i + 1)
		})
	}
	return step(0)
}

// policyReason returns the managed-policy refusal of a plugin.enable
// error ("" for any other error): the daemon's sentence, which names the
// plugin and the policy file (EXT-14).
func policyReason(err error) string {
	var re *daemonlink.RPCError
	if !errors.As(err, &re) || re.Message != "plugin_blocked_by_policy" {
		return ""
	}
	if data, ok := re.Data.(map[string]any); ok {
		if reason, _ := data["reason"].(string); reason != "" {
			return kit.Clean(reason)
		}
	}
	return "blocked by the managed plugin policy"
}
