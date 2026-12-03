package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// /focus toggles the focus view (TERM-10): only the current turn's
// prompt, a one-line tool summary and the final answer. The setting
// persists in tui.json when the host can save it.
func init() {
	commands.Register(&commands.Command{
		Name:        "focus",
		Description: "Show only the current turn (prompt, tool summary, answer)",
		Run: func(h commands.Host, _ string) tea.Cmd {
			if hh, ok := h.(host); ok {
				return hh.m.toggleFocusView()
			}
			return nil
		},
	})
}

// focusSavedMsg reports the tui.json write.
type focusSavedMsg struct{ err error }

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(focusSavedMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd {
				if err := msg.(focusSavedMsg).err; err != nil {
					m.toasts.Show("Focus view not saved: "+term.Sanitize(err.Error(), term.Inline), m.now, 4*time.Second)
				}
				return nil
			}
		}
		return nil
	})
}

func (m *Model) toggleFocusView() tea.Cmd {
	m.ti.focusView = !m.ti.focusView
	m.tr.Bottom()
	txt := "Focus view disabled"
	if m.ti.focusView {
		txt = "Focus view enabled"
	}
	m.toasts.Show(txt, m.now, 3*time.Second)
	save, on := m.o.SaveFocus, m.ti.focusView
	if save == nil {
		return nil
	}
	return func() tea.Msg { return focusSavedMsg{err: save(on)} }
}
