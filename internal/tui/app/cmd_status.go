package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "status",
		Description: "Show version, connection, session and daemon capabilities",
		Run: func(h commands.Host, _ string) tea.Cmd {
			return h.Push(dialogs.NewInfo("status", "Status", h.StatusLines()))
		},
	})
}
