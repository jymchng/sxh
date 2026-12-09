package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// The context warning (Claude Code's token-warning notification): the
// session's context level comes from session.context, read again when
// the attach completes, after a model call's usage and after a
// compaction (COMPACT-05).

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.contextPressureRefresh() })
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if ch.Usage || ch.Reset || ch.Turns {
			return m.contextPressureRefresh()
		}
		return nil
	})
}

// contextPressureRefresh reads the session's context level.
func (m *Model) contextPressureRefresh() tea.Cmd {
	if m.s == nil || m.sid() == "" || !m.gate("context") {
		return nil
	}
	sid := m.sid()
	return call(m, "session.context", map[string]any{"session_id": sid}, func(m *Model, p statusline.ContextPressure, err error) tea.Cmd {
		if err != nil || m.sid() != sid {
			return nil
		}
		m.s.SetExt(statusline.ExtContextPressure, p)
		return m.resumeSizeCheck(p)
	})
}
