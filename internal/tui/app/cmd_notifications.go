package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// /notifications (Claude Code 2.1.358 with the server flag
// tengu_eager_garden, the flag of the header's effort level; live,
// captures/cc-2.1.358/flags/notifications.txt). Without the flag the
// command does not exist ("Unknown command: /notifications", nothing in
// the menu). sxh has it behind the same switch as the header,
// SXH_HEADER_EFFORT (OWN-033, OWN-122).
//
//	▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔
//	  Notifications
//
//	  No notifications
//
//	  s to open settings · esc to close
//
// "s" opens Settings on the Config tab with the Local notifications row
// alone under the search field; Esc closes the panel; Enter, the arrows
// and the other keys do nothing; arguments are ignored and the command
// leaves no record. Only the empty panel was captured: no entry could
// be made to appear in an isolated run (footer notices, a permission
// prompt left waiting, an idle minute, the terminal bell channel and a
// terminal reported as unfocused were tried), so sxh lists none.

const notificationsID = "notifications"

const (
	notificationsTitle = "Notifications"
	notificationsEmpty = "No notifications"
	notificationsHint  = "s to open settings · esc to close"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "notifications",
		Description: "Show this session's notifications",
		Enabled:     func(commands.Host) bool { return headerNamesEffort() },
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.openNotifications()
		},
	})
}

func (m *Model) openNotifications() tea.Cmd {
	return m.Push(&kit.TextPane{
		PaneID: notificationsID, Heading: notificationsTitle, Hint: notificationsHint,
		Render: func(env dialogs.Env, _ int) []string {
			return []string{"  " + kit.Dim(env, notificationsEmpty)}
		},
		OnAction: func(a keymap.Action, _ string) (bool, tea.Cmd) {
			// Enter does not close the panel (TextPane's default).
			return a == keymap.SelectAccept, nil
		},
		OnKey: func(msg tea.KeyPressMsg) (bool, tea.Cmd) {
			if msg.String() != "s" {
				return true, nil
			}
			m.cfg.only = "notifChannel"
			return true, tea.Batch(dialogs.Close(notificationsID, ""), func() tea.Msg {
				return later(func(m *Model) tea.Cmd { return m.OpenConfig(ConfigTabName) })
			})
		},
	})
}
