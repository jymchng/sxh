package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "help",
		ArgHint:     "[command]",
		Description: "Show help and available commands",
		Run: func(h commands.Host, args string) tea.Cmd {
			hh, isHost := h.(host)
			// `/help <command>`: the command's usage, shown and never
			// sent to the model (Claude Code: display "displayOnly").
			if name := strings.TrimPrefix(strings.TrimSpace(args), "/"); name != "" && isHost {
				if usage, ok := hh.m.commandUsage(name); ok {
					return hh.m.record("help", args, usage, recDisplayOnly, noticeFallback(usage))
				}
			}
			var rows, custom []dialogs.HelpCommand
			for _, e := range h.Commands() {
				if e.Unavailable != "" {
					continue // disabled commands are not listed
				}
				rows = append(rows, dialogs.HelpCommand{Name: e.Name, ArgHint: e.ArgHint, Description: e.Description})
			}
			if isHost {
				bundled, other := hh.m.customHelpRows()
				rows = append(rows, bundled...)
				custom = other
			}
			d := dialogs.NewHelp(rows, custom)
			if isHost {
				m := hh.m
				d.Rows = func() int { return m.h }
			}
			return h.Push(d)
		},
	})
}

// commandUsage is `/help <name>`'s text for an enabled, listed command
// (built-in, by name or alias, or custom).
func (m *Model) commandUsage(name string) (string, bool) {
	if c, ok := commands.Lookup(name); ok {
		for _, e := range m.commandEntries() {
			if e.Command.Name == c.Name {
				if e.Unavailable != "" {
					return "", false
				}
				return dialogs.HelpUsage(e.Name, e.ArgHint, e.Description, e.Aliases, true), true
			}
		}
		return "", false // hidden
	}
	for _, it := range feature[customCmds](m, "custom").items {
		if strings.EqualFold(it.Name, name) {
			return dialogs.HelpUsage(it.Name, it.ArgHint, it.Description, nil, it.Scope == "bundled"), true
		}
	}
	return "", false
}

// customHelpRows splits the daemon's custom commands, skills and MCP
// prompts as Claude Code's /help does: bundled skills join the Commands
// tab, the rest are the Custom commands tab. A built-in of the same name
// wins. Descriptions carry Claude Code's source labels (customLabel).
func (m *Model) customHelpRows() (bundled, custom []dialogs.HelpCommand) {
	for _, it := range feature[customCmds](m, "custom").items {
		if _, builtin := commands.Lookup(it.Name); builtin {
			continue
		}
		row := helpRow(it)
		if it.Scope == "bundled" {
			bundled = append(bundled, row)
		} else {
			custom = append(custom, row)
		}
	}
	return bundled, custom
}

func helpRow(it composer.MenuItem) dialogs.HelpCommand {
	return dialogs.HelpCommand{Name: it.Name, ArgHint: it.ArgHint, Description: strings.TrimPrefix(it.Description, workflowMenuPrefix)}
}
