package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	hooksdlg "github.com/sxh-io/sxh/internal/tui/dialogs/hooks"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /hooks (CMD-36, EXT-03): the read-only list of hooks.list (BE-D2).

func init() {
	commands.Register(&commands.Command{
		Name:        "hooks",
		Description: "Show the hooks that run on tool calls, prompts and session events",
		Gate:        string(daemonlink.GateHooks),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return extOpen(m, "hooks.list", hooksdlg.New)
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(hooksdlg.Refresh); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			return extReload[hooksdlg.List, *hooksdlg.Dialog](m, hooksdlg.ID, "hooks.list", "", theme.Text)
		}
	})
}
