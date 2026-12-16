package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// The context warning (Claude Code's token warning notification): the
// session's context level comes from session.context, read again when
// the attach completes, and after a turn or a compaction changed the
// context (COMPACT-05).
//
// session.context is one of the daemon's slowest reads (W1/W2 of
// docs/perf/research/wire.md), so bursts are merged (PERF-WIRE-06): a
// model call's usage or a compaction marks the level stale, and one read
// follows a short debounce later, turn running or not, as Claude Code
// refreshes its figures after each model call. Marks within the
// debounce make one read; nothing marked reads nothing.

// contextRefreshDebounce is how long a stale context level waits before
// it is read, so a burst of usage events makes one read.
const contextRefreshDebounce = 150 * time.Millisecond

type contextRefreshState struct {
	stale bool      // usage or a compaction since the last read
	due   time.Time // when the debounced read runs (zero: none armed)
}

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.contextPressureRefresh() })
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		st := feature[contextRefreshState](m, "context_refresh")
		if ch.Reset {
			st.stale, st.due = false, time.Time{}
			return m.contextPressureRefresh()
		}
		if ch.Usage {
			st.stale = true
		}
		if st.stale && st.due.IsZero() {
			st.due = m.now.Add(contextRefreshDebounce)
		}
		return nil
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		return feature[contextRefreshState](m, "context_refresh").due
	})
	RegisterFrameHook(func(m *Model) tea.Cmd { return m.contextRefreshDue() })
}

// contextRefreshDue reads the context level once its debounce is over.
func (m *Model) contextRefreshDue() tea.Cmd {
	st := feature[contextRefreshState](m, "context_refresh")
	if st.due.IsZero() || m.now.Before(st.due) {
		return nil
	}
	st.due, st.stale = time.Time{}, false
	return m.contextPressureRefresh()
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
