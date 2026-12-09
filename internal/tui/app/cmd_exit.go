package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "exit",
		Aliases:     []string{"quit"},
		Description: "Exit the CLI",
		Run: func(h commands.Host, _ string) tea.Cmd {
			return h.Exit()
		},
	})
}
