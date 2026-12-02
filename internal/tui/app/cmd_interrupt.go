package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "interrupt",
		Aliases:     []string{"stop"},
		Description: "Interrupt the running turn",
		Run: func(h commands.Host, _ string) tea.Cmd {
			return h.Interrupt()
		},
	})
}
