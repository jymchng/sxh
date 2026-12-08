package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "clear",
		ArgHint:     "[name]",
		Aliases:     []string{"reset", "new"},
		Description: "Start a new session with empty context; loops carry over, and the old one stays in /resume",
		Run: func(h commands.Host, _ string) tea.Cmd {
			return h.NewSession()
		},
	})
}
