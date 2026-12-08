package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "help",
		ArgHint:     "[command]",
		Description: "Show help and available commands",
		Run: func(h commands.Host, _ string) tea.Cmd {
			var rows []dialogs.HelpCommand
			for _, e := range h.Commands() {
				rows = append(rows, dialogs.HelpCommand{
					Name: e.Name, ArgHint: e.ArgHint, Description: e.Description, Unavailable: e.Unavailable,
				})
			}
			var custom []dialogs.HelpCommand
			if hh, ok := h.(host); ok {
				custom = hh.m.customHelpRows()
			}
			return h.Push(dialogs.NewHelp(rows, custom))
		},
	})
}

// customHelpRows is the Custom commands tab of /help: the daemon's
// custom commands, skills and MCP prompts, labelled by source.
func (m *Model) customHelpRows() []dialogs.HelpCommand {
	var out []dialogs.HelpCommand
	for _, it := range feature[customCmds](m, "custom").items {
		if _, builtin := commands.Lookup(it.Name); builtin {
			continue // a built-in of the same name wins
		}
		desc := it.Description
		if it.Source != "" {
			desc = strings.TrimSpace(desc + " (" + it.Source + ")")
		}
		out = append(out, dialogs.HelpCommand{Name: it.Name, ArgHint: it.ArgHint, Description: desc})
	}
	return out
}
