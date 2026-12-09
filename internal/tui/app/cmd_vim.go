package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
)

// /vim is Claude Code 2.1.337's redirect stub (F2n("vim", "Editor
// mode"), gate tengu_maple_sundial on): a hidden command that opens the
// Settings dialog on Config under the suggestion line "/vim moved →
// Editor mode in /config", and records that line when the dialog
// closes. The editor mode itself is the Config tab's "Editor mode" row
// (editorMode, normal or vim; COMP-27). Owner question: Claude Code's
// default build has the gate off, where /vim is an unknown command.

// vimMoved is Claude Code's redirect line.
const vimMoved = "/vim moved → Editor mode in /config"

func init() {
	commands.Register(&commands.Command{
		Name:        "vim",
		Description: "Editor mode moved to /config",
		Hidden:      true,
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := h.(host).m
			m.openedBy(cfgdlg.ID, "vim", "")
			return m.openConfigWith(ConfigTabName, vimMoved)
		},
	})
}
