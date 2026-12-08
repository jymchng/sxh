package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// /focus toggles the focus view (TERM-10): only the current turn's
// prompt, a one-line tool summary and the final answer. The setting
// persists in the user settings (sxhTui.focusView) when they can be written.
func init() {
	commands.Register(&commands.Command{
		Name:        "focus",
		Description: "Toggle focus view: just your prompt, summary, and response",
		Run: func(h commands.Host, _ string) tea.Cmd {
			if hh, ok := h.(host); ok {
				return hh.m.toggleFocusView()
			}
			return nil
		},
	})
}

// focusSavedMsg reports a failed write of the preference.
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
	// Claude Code (fullscreen) records the outcome as a system line.
	rec := m.record("focus", "", txt, recSystem, toastFallback(txt, 3*time.Second))
	if m.o.Prefs == nil {
		return rec
	}
	return tea.Batch(rec, m.setPrefsThen(func(m *Model, err error) tea.Cmd {
		if err != nil {
			return func() tea.Msg { return focusSavedMsg{err: err} }
		}
		return nil
	}, prefs.Change{Pref: prefs.FocusView, Value: m.ti.focusView}))
}
