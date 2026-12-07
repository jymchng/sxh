package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// /vim toggles vim mode (COMP-27) and stores the choice as editorMode
// ("vim" or "normal") in the user settings, where Claude Code keeps it.

func init() {
	commands.Register(&commands.Command{
		Name:        "vim",
		Description: "Toggle between vim and normal editing modes",
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := h.(host).m
			on := !m.comp.VimEnabled()
			m.comp.SetVim(on, m.o.VimRemaps)
			mode, msg := "normal", "Editor mode set to normal"
			if on {
				mode, msg = "vim", "Editor mode set to vim · Esc for NORMAL, i for INSERT"
			}
			m.toasts.Show(msg, m.now, 5*time.Second)
			return m.setPref(prefs.EditorMode, mode)
		},
	})
}
