package app

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
)

// /plugin's argument completions (CMD-53), as Claude Code 2.1.339's
// getPluginArgumentCompletions, for the verbs sxh has. The other
// commands' providers are in cmd_arg_complete.go.

func init() {
	argCompleters["plugin"] = pluginCompletions
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		v := m.comp.Value()
		switch {
		case (strings.HasPrefix(v, "/plugin ") || strings.HasPrefix(v, "/plugins ")) && m.gate(string(daemonlink.GatePlugins)):
			st := feature[pluginNames](m, "pluginnames")
			if st.loading || (st.sid == m.sid() && m.now.Sub(st.at) < 5*time.Second) {
				return nil
			}
			st.loading = true
			return call(m, "plugin.list", map[string]any{"session_id": m.sid()}, func(m *Model, l plugdlg.List, err error) tea.Cmd {
				st := feature[pluginNames](m, "pluginnames")
				st.loading, st.at, st.sid = false, m.now, m.sid()
				if err == nil {
					st.plugins, st.markets = l.Plugins, l.Marketplaces
				}
				return nil
			})
		}
		return nil
	})
}

// pluginNames caches plugin.list for /plugin's completions (as mcpNames).
type pluginNames struct {
	sid     string
	at      time.Time
	loading bool
	plugins []plugdlg.Plugin
	markets []plugdlg.Marketplace
}

// pluginSubcommands are Claude Code 2.1.339's first words of /plugin
// (without `directory`, the Anthropic directory, and `stats`).
var pluginSubcommands = []commands.Completion{
	{Value: "list", Description: "List installed plugins"},
	{Value: "enable", Description: "Turn on an installed plugin"},
	{Value: "disable", Description: "Turn off an installed plugin"},
	{Value: "install", Description: "Install a plugin from a marketplace"},
	{Value: "uninstall", Description: "Remove an installed plugin"},
	{Value: "marketplace", Description: "Manage plugin marketplaces"},
}

// marketSubcommands are Claude Code's words after /plugin marketplace.
var marketSubcommands = []commands.Completion{
	{Value: "add", Description: "Add a marketplace from a URL or path"},
	{Value: "remove", Description: "Remove a known marketplace"},
	{Value: "update", Description: "Refresh a marketplace from its source"},
	{Value: "list", Description: "List known marketplaces"},
}

// pluginListFlags are Claude Code's completions after /plugin list.
var pluginListFlags = []commands.Completion{
	{Value: "--enabled", Description: "Show only plugins that are on", Final: true},
	{Value: "--disabled", Description: "Show only plugins that are off", Final: true},
}

// pluginMatch is Claude Code's filter of /plugin completions: the values
// that start with the word, then those that contain it.
func pluginMatch(cs []commands.Completion, word string) []commands.Completion {
	if word == "" {
		return cs
	}
	w := strings.ToLower(word)
	var pre, in []commands.Completion
	for _, c := range cs {
		v := strings.ToLower(c.Value)
		switch {
		case strings.HasPrefix(v, w):
			pre = append(pre, c)
		case strings.Contains(v, w):
			in = append(in, c)
		}
	}
	return append(pre, in...)
}

// pluginCompletions is Claude Code's getPluginArgumentCompletions for the
// verbs sxh has: the verb, then the installed plugins it applies to
// (enable: the ones off; disable: the ones on) with their version, or
// list's filters.
func pluginCompletions(h commands.Host, args []string, partial string) []commands.Completion {
	words := append(slices.Clone(args), partial)
	word := partial
	m := modelOf(h)
	if m == nil {
		return nil
	}
	st := feature[pluginNames](m, "pluginnames")
	markets := m.gate("plugin_marketplaces")
	if len(words) == 1 {
		subs := pluginSubcommands
		if !markets {
			subs = slices.DeleteFunc(slices.Clone(subs), func(c commands.Completion) bool {
				return c.Value == "install" || c.Value == "marketplace"
			})
		}
		return pluginMatch(subs, word)
	}
	verb := strings.ToLower(words[0])
	if len(words) == 3 && markets && (verb == "marketplace" || verb == "market") {
		// /plugin marketplace remove|update <name>: the marketplaces,
		// with their source.
		switch strings.ToLower(words[1]) {
		case "remove", "rm", "update":
			var out []commands.Completion
			for _, mk := range st.markets {
				out = append(out, commands.Completion{Value: mk.Name, Description: nonEmpty(mk.SourceLabel, mk.Source), Final: true})
			}
			slices.SortFunc(out, func(a, b commands.Completion) int { return strings.Compare(a.Value, b.Value) })
			return pluginMatch(out, word)
		}
		return nil
	}
	if len(words) != 2 {
		return nil
	}
	switch verb {
	case "list", "ls":
		return pluginMatch(pluginListFlags, word)
	case "marketplace", "market":
		if !markets {
			return nil
		}
		return pluginMatch(marketSubcommands, word)
	case "install", "i":
		// The marketplaces' plugins not installed yet, by id; nothing
		// for a path.
		if !markets || strings.ContainsAny(word, "/\\") {
			return nil
		}
		var out []commands.Completion
		for _, mk := range st.markets {
			for _, o := range mk.Plugins {
				if !o.Installed && o.ID != "" {
					out = append(out, commands.Completion{Value: o.ID, Description: o.Description, Final: true})
				}
			}
		}
		slices.SortFunc(out, func(a, b commands.Completion) int { return strings.Compare(a.Value, b.Value) })
		return pluginMatch(out, word)
	case "enable", "disable", "uninstall":
		var out []commands.Completion
		for _, p := range st.plugins {
			on := p.Status == "enabled"
			if (verb == "enable" && on) || (verb == "disable" && !on) {
				continue
			}
			c := commands.Completion{Value: p.Name, Final: true}
			if p.Version != "" && p.Version != "unknown" {
				c.Description = "v" + p.Version
			}
			out = append(out, c)
		}
		slices.SortFunc(out, func(a, b commands.Completion) int { return strings.Compare(a.Value, b.Value) })
		return pluginMatch(out, word)
	}
	return nil
}
