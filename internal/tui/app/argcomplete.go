package app

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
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
		if !strings.HasPrefix(m.comp.Value(), "/mcp ") || !m.gate(string(daemonlink.GateMCP)) {
			return nil
		}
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
