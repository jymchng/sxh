package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "help",
		Description: "Show help and available commands",
		Run: func(h commands.Host, _ string) tea.Cmd {
			var rows []dialogs.HelpCommand
			for _, e := range h.Commands() {
				rows = append(rows, dialogs.HelpCommand{
					Name: e.Name, ArgHint: e.ArgHint, Description: e.Description, Unavailable: e.Unavailable,
				})
			}
			return h.Push(dialogs.NewHelp(rows))
		},
	})
}
