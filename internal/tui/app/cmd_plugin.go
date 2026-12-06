package app

import (
	"errors"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /plugin [validate <path>|enable <name>|disable <name>] and
// /reload-plugins (CMD-38, EXT-14, EXT-16, EXT-17). Data and actions:
// plugin.list, plugin.enable (with the reviewed digest), plugin.disable,
// plugin.validate, extensions.reload (BE-D2). sxh-daemon has no marketplace.

func init() {
	commands.Register(&commands.Command{
		Name: "plugin", Aliases: []string{"plugins"}, ArgHint: "[validate <path>|enable|disable <name>]",
		Description: "Manage plugins: list, review and enable, disable, validate",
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
		Description: "Rescan plugins and everything they provide now",
		Gate:        string(daemonlink.GateReload),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			// --force (Claude Code) is accepted: sxh-daemon always rescans.
			return m.reloadExtensions(func(r reloadResult) []string {
				c := r.Counts
				return []string{
					kit.Plural(c.Plugins, "plugin"), kit.Plural(c.Skills, "skill"), kit.Plural(c.Commands, "command"),
					kit.Plural(c.Agents, "agent"), kit.Plural(c.Hooks, "hook"), kit.Plural(c.MCPServers, "MCP server"),
					kit.Plural(c.OutputStyles, "output style"), kit.Plural(c.Themes, "theme"),
				}
			})
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case plugdlg.Enable, plugdlg.Disable, plugdlg.Refresh:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.pluginIntent(msg) }
		}
		return nil
	})
}

// Claude Code keeps "❯ /plugin" with no output when its dialog closes
// (a user record of "(no content)"), and the outcome of /plugin <args>
// as a user record (docs/cc-parity/local-command-records.md).
func init() {
	for _, id := range []string{plugdlg.ID, plugdlg.ValidationID} {
		recordOnClose(id, func(*Model, *dialogOpener, string) (string, recOpts, bool) { return "", recUser, true })
	}
}

func (m *Model) pluginReload(flash string, tok theme.Token) tea.Cmd {
	return extReload[plugdlg.List, *plugdlg.Dialog](m, plugdlg.ID, "plugin.list", flash, tok)
}

func (m *Model) pluginParams(name, scope string) map[string]any {
	return map[string]any{"name": name, "scope": scope, "session_id": m.sid()}
}

func (m *Model) pluginCommand(args string) tea.Cmd {
	const usage = "Usage: /plugin [validate <path>|enable <name>|disable <name>]"
	if args == "" {
		m.openedBy(plugdlg.ID, "plugin", "")
		return extOpen(m, "plugin.list", plugdlg.New)
	}
	user := func(text string, d time.Duration) tea.Cmd {
		return m.record("plugin", args, text, recUser, toastFallback(text, d))
	}
	verb, rest, _ := strings.Cut(args, " ")
	rest = strings.TrimSpace(rest)
	verb = strings.ToLower(verb)
	if rest == "" || (verb != "validate" && verb != "enable" && verb != "disable") {
		return user(usage, 5*time.Second)
	}
	if verb == "validate" {
		path := rest
		if !filepath.IsAbs(path) {
			// sxh-daemon wants an absolute path of its host: relative paths are
			// taken from the session's workspace.
			path = filepath.Join(m.s.Info().WorkspacePath, path)
		}
		return call(m, "plugin.validate", map[string]any{"path": path}, func(m *Model, v plugdlg.Validation, err error) tea.Cmd {
			if err != nil {
				return m.recordFailed("plugin", args, "plugin.validate", err)
			}
			if v.Path == "" {
				v.Path = path
			}
			m.openedBy(plugdlg.ValidationID, "plugin", args)
			return m.Push(plugdlg.NewValidation(v))
		})
	}
	// enable and disable need the plugin's scope (and enable its digest,
	// reviewed in the trust prompt): read the list first.
	return call(m, "plugin.list", map[string]any{"session_id": m.sid()}, func(m *Model, l plugdlg.List, err error) tea.Cmd {
		if err != nil {
			return m.recordFailed("plugin", args, "plugin.list", err)
		}
		p, ok := l.Find(rest, "")
		if !ok {
			return user("No plugin named "+kit.Clean(rest)+" (see /plugin)", 5*time.Second)
		}
		if verb == "enable" {
			if p.Status == "enabled" {
				return user("Plugin "+kit.Clean(p.Name)+" is already enabled", 4*time.Second)
			}
			if p.Policy == "blocked" {
				return user("Not enabled: "+kit.Clean(p.PolicyReason), 8*time.Second)
			}
			m.openedBy(plugdlg.ID, "plugin", args)
			d := plugdlg.New(l)
			d.Baseline(m.s.Ext(kit.ExtRevKey))
			d.Review(p)
			return m.Push(d)
		}
		return call(m, "plugin.disable", m.pluginParams(p.Name, p.Scope), func(m *Model, r plugdlg.Plugin, err error) tea.Cmd {
			if err != nil {
				return m.recordFailed("plugin", args, "plugin.disable", err)
			}
			text := "Disabled plugin " + kit.Clean(p.Name) + " (" + kit.Clean(p.Scope) + " scope) · status " + kit.Clean(r.Status)
			return m.record("plugin", args, text, recUser, noticeFallback(text))
		})
	})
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
			return m.pluginReload(okText, theme.Success)
		}
	}
	switch v := msg.(type) {
	case plugdlg.Refresh:
		return m.pluginReload("", theme.Text)
	case plugdlg.Enable:
		p := m.pluginParams(v.Name, v.Scope)
		p["digest"] = v.Digest
		return call(m, "plugin.enable", p, done("plugin.enable", "Enabled "+v.Name+" · its components take effect from the next model call"))
	case plugdlg.Disable:
		return call(m, "plugin.disable", m.pluginParams(v.Name, v.Scope), done("plugin.disable", "Disabled "+v.Name))
	}
	return nil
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
