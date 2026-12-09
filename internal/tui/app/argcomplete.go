package app

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// argCompletions feeds the "/" overlay with a command's argument values
// (CMD-53, Claude Code's getArgumentCompletions): a command that can run
// and declares Complete offers the values its first argument may take.
func (m *Model) argCompletions(name, args string) []composer.ArgCompletion {
	c, ok := commands.Lookup(name)
	if !ok || c.Complete == nil || commands.Availability(c, m.gate) != "" {
		return nil
	}
	var out []composer.ArgCompletion
	for _, v := range c.Complete(host{m}, args) {
		out = append(out, composer.ArgCompletion{Value: v.Value, Description: v.Description})
	}
	return out
}

// effortCompletions: the model's levels, then auto.
var effortCompletions = commands.First(func(h commands.Host) []commands.Completion {
	levels := defaultEffortLevels
	if m := modelOf(h); m != nil {
		if lv := m.currentEffortLevels(); len(lv) > 0 {
			levels = lv
		}
	}
	var out []commands.Completion
	for _, l := range append(append([]string(nil), levels...), "auto") {
		d := effortDescriptions[l]
		if l == "auto" {
			d = "Use the default level"
		}
		out = append(out, commands.Completion{Value: l, Description: d})
	}
	return out
})

// modelCompletions: the daemon's model catalog, by model id, with the
// model's display name.
var modelCompletions = commands.First(func(h commands.Host) []commands.Completion {
	m := modelOf(h)
	if m == nil {
		return nil
	}
	var out []commands.Completion
	seen := map[string]bool{}
	for _, info := range state.ModelCatalog(m.s) {
		if info.Model == "" || seen[info.Model] {
			continue
		}
		seen[info.Model] = true
		out = append(out, commands.Completion{Value: info.Model, Description: info.Display})
	}
	return out
})

// mcpSubcommands are Claude Code 2.1.339's first words of /mcp.
var mcpSubcommands = []commands.Completion{
	{Value: "reconnect", Description: "Reconnect a server"},
	{Value: "enable", Description: "Turn a server on"},
	{Value: "disable", Description: "Turn a server off"},
}

// mcpNames caches the session's MCP servers for /mcp's completions: the
// list is fetched (mcp.list) while the draft starts with "/mcp ", at most
// every few seconds, since completions are drawn, not requested.
type mcpNames struct {
	sid     string
	at      time.Time
	loading bool
	servers []mcpdlg.Server
}

func init() {
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		v := m.comp.Value()
		switch {
		case strings.HasPrefix(v, "/mcp ") && m.gate(string(daemonlink.GateMCP)):
			st := feature[mcpNames](m, "mcpnames")
			if st.loading || (st.sid == m.sid() && m.now.Sub(st.at) < 5*time.Second) {
				return nil
			}
			st.loading = true
			return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
				st := feature[mcpNames](m, "mcpnames")
				st.loading, st.at, st.sid = false, m.now, m.sid()
				if err == nil {
					st.servers = l.Servers
				}
				return nil
			})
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

// mcpCompletions is Claude Code's getMcpArgumentCompletions: the verb,
// then the servers it applies to (enable: the ones turned off; reconnect
// and disable: the others), each with "failed" or "needs sign-in" when
// so, then "all".
func mcpCompletions(h commands.Host, args string) []commands.Completion {
	words := strings.Split(args, " ")
	if len(words) == 1 {
		return commands.Prefixed(mcpSubcommands, words[0])
	}
	verb := words[0]
	if len(words) != 2 || !slices.ContainsFunc(mcpSubcommands, func(c commands.Completion) bool { return c.Value == verb }) {
		return nil
	}
	m := modelOf(h)
	if m == nil {
		return nil
	}
	var out []commands.Completion
	for _, s := range feature[mcpNames](m, "mcpnames").servers {
		if s.Name == "ide" || s.Name == "all" || strings.ContainsAny(s.Name, " \t") {
			continue
		}
		off := s.Status == "disabled" || !s.Enabled
		if off != (verb == "enable") {
			continue
		}
		c := commands.Completion{Value: s.Name}
		switch s.Status {
		case "failed":
			c.Description = "failed"
		case "needs_auth":
			c.Description = "needs sign-in"
		}
		out = append(out, c)
	}
	all := commands.Completion{Value: "all"}
	if verb == "reconnect" {
		all.Description = "Servers that failed or need sign-in"
	}
	return commands.Prefixed(append(out, all), words[1])
}

// configCompletions is Claude Code's getConfigArgumentCompletions for
// `/config key=value …`: the keys that have values ("key=", with up to
// four of them as the description), then, after "=", the key's values.
func configCompletions(h commands.Host, args string) []commands.Completion {
	m := modelOf(h)
	if m == nil {
		return nil
	}
	word := args[strings.LastIndex(args, " ")+1:]
	type key struct {
		id   string
		vals []string
	}
	var keys []key
	for _, r := range configRows() {
		if (r.hidden != nil && r.hidden(m)) || r.panelOnly {
			continue
		}
		kind := r.kind
		if r.kindOf != nil {
			kind = r.kindOf(m)
		}
		var vals []string
		switch kind {
		case cfgdlg.Bool:
			vals = []string{"true", "false"}
		case cfgdlg.Enum, cfgdlg.Menu:
			for _, o := range m.rowOptions(r) {
				vals = append(vals, o.Value)
			}
		}
		if len(vals) > 0 {
			keys = append(keys, key{r.id, vals})
		}
	}
	id, val, hasEq := strings.Cut(word, "=")
	var out []commands.Completion
	if !hasEq {
		slices.SortFunc(keys, func(a, b key) int { return strings.Compare(a.id, b.id) })
		for _, k := range keys {
			if strings.HasPrefix(strings.ToLower(k.id), strings.ToLower(word)) {
				out = append(out, commands.Completion{Value: k.id + "=", Description: strings.Join(k.vals[:min(4, len(k.vals))], " | ")})
			}
		}
		return out
	}
	for _, k := range keys {
		if strings.EqualFold(k.id, id) {
			for _, v := range k.vals {
				if strings.HasPrefix(strings.ToLower(v), strings.ToLower(val)) {
					out = append(out, commands.Completion{Value: k.id + "=" + v})
				}
			}
		}
	}
	return out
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
	{Value: "--enabled", Description: "Show only plugins that are on"},
	{Value: "--disabled", Description: "Show only plugins that are off"},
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
func pluginCompletions(h commands.Host, args string) []commands.Completion {
	words := strings.Split(args, " ")
	word := words[len(words)-1]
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
				out = append(out, commands.Completion{Value: mk.Name, Description: nonEmpty(mk.SourceLabel, mk.Source)})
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
					out = append(out, commands.Completion{Value: o.ID, Description: o.Description})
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
			c := commands.Completion{Value: p.Name}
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
