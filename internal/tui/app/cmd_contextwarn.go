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
// docs/perf/research/wire.md), so it is read at most once per turn end
// (PERF-WIRE-06): a model call's usage or a compaction only marks the
// level stale; once no turn runs, one read follows after a short
// debounce, which also folds the events that close a turn into one
// read. A turn that recorded no usage (cancelled before any model call)
// reads nothing.

// contextRefreshDebounce is how long a stale context level waits once
// the session is idle, so the events that end a turn make one read.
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
		if st.stale && st.due.IsZero() && m.s.ActiveTurn() == nil {
			st.due = m.now.Add(contextRefreshDebounce)
		}
		return nil
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		return feature[contextRefreshState](m, "context_refresh").due
	})
	RegisterFrameHook(func(m *Model) tea.Cmd {
		st := feature[contextRefreshState](m, "context_refresh")
		if st.due.IsZero() || m.now.Before(st.due) {
			return nil
		}
		st.due = time.Time{}
		if m.s.ActiveTurn() != nil {
			return nil // a new turn started: its end reads the level
		}
		st.stale = false
		return m.contextPressureRefresh()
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
