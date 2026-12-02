package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

// /todos shows the whole checklist (PLAN-08); Ctrl+T toggles the live
// block (KEY-04).
func init() {
	commands.Register(&commands.Command{
		Name:        "todos",
		Description: "Show the todo list",
		Gate:        string(daemonlink.GateTodos),
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := h.(host).m
			return tea.Batch(m.Push(dialogs.Todos{}), m.seedTodos())
		},
	})
}
