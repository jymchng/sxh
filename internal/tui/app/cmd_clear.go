package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "clear",
		Aliases:     []string{"new", "reset"},
		Description: "Start a new session in this workspace; the old one keeps running in sxh-daemon",
		Run: func(h commands.Host, _ string) tea.Cmd {
			return h.NewSession()
		},
	})
}
