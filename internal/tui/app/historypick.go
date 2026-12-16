package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs/historypick"
	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// Ctrl+R (history:search) opens Claude Code 2.1.339's prompt history
// picker (COMP-06, dialogs/historypick), pre-filled with the draft; the
// prompt chosen replaces the draft without being submitted.

func init() {
	RegisterActionHandler(keymap.HistorySearchAction, func(m *Model, _ string) tea.Cmd {
		return m.openHistoryPicker()
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(historypick.PickMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd {
				if e, ok := msg.(historypick.PickMsg).Ref.(composer.HistoryEntry); ok {
					m.comp.UseHistory(e)
				}
				return nil
			}
		}
		return nil
	})
}

var pickScopes = map[string]composer.Scope{
	"session":    composer.ScopeSession,
	"project":    composer.ScopeWorkspace,
	"everywhere": composer.ScopeAll,
}

func (m *Model) openHistoryPicker() tea.Cmd {
	if m.comp.Disabled() != "" || m.dlg.Get(historypick.ID) != nil {
		return nil
	}
	if m.s.HasOlder() {
		// The session's prompts from every client: the older items are
		// read first (PERF-HIST-06).
		return m.whenHistory(func(m *Model) tea.Cmd { return m.openHistoryPicker() })
	}
	m.comp.CloseMenu()
	load := func(scope string) ([]historypick.Item, bool) {
		entries, failed := m.comp.PromptHistory(pickScopes[scope])
		items := make([]historypick.Item, len(entries))
		for i, e := range entries {
			display := e.Text
			if e.Display != "" && len(e.Pastes) > 0 {
				display = e.Display
			}
			items[i] = historypick.Item{Display: display, Expanded: e.Text, TS: e.TS, Ref: e}
		}
		return items, failed
	}
	m.dlg.Push(historypick.New(load, m.comp.Value(), m.comp.VimEnabled()))
	return nil
}
