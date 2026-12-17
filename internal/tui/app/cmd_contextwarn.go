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
//
// A daemon with feature context_changed_event pushes the level instead
// (PERF-WIRE-15): the link subscribes with {accept: ["context.changed"]}
// and the daemon sends context.changed after each model call and
// compaction, debounced as above, with what session.context would
// answer then. The TUI applies the pushed level and reads session.context
// only when a session is loaded. A read answered after a push is older
// than the push: its answer is dropped (the stale-answer rule of
// freshAsync).

// contextRefreshDebounce is how long a stale context level waits before
// it is read, so a burst of usage events makes one read.
const contextRefreshDebounce = 150 * time.Millisecond

type contextRefreshState struct {
	stale bool      // usage or a compaction since the last read
	due   time.Time // when the debounced read runs (zero: none armed)
	// pushes counts the context.changed events applied: a read issued
	// before the latest one is stale.
	pushes int64
}

// gateContextChanged is the daemon feature of the pushed context level.
const gateContextChanged = "context_changed_event"

// contextPushed reports whether the daemon pushes the context level.
func (m *Model) contextPushed() bool { return m.gate(gateContextChanged) }

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.contextPressureRefresh() })
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		st := feature[contextRefreshState](m, "context_refresh")
		if ch.Reset {
			st.stale, st.due = false, time.Time{}
			return m.contextPressureRefresh()
		}
		if ch.Usage && !m.contextPushed() {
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
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "context.changed" || ev.SessionID != m.sid() {
			return nil
		}
		var p statusline.ContextPressure
		if ev.Decode(&p) != nil {
			return nil
		}
		feature[contextRefreshState](m, "context_refresh").pushes++
		return m.applyContextPressure(p)
	})
}

// applyContextPressure stores a context level (read or pushed) and runs
// what follows a new level.
func (m *Model) applyContextPressure(p statusline.ContextPressure) tea.Cmd {
	m.s.SetExt(statusline.ExtContextPressure, p)
	return m.resumeSizeCheck(p)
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
	st := feature[contextRefreshState](m, "context_refresh")
	seen := st.pushes
	return call(m, "session.context", map[string]any{"session_id": sid}, func(m *Model, p statusline.ContextPressure, err error) tea.Cmd {
		if err != nil || m.sid() != sid || feature[contextRefreshState](m, "context_refresh").pushes != seen {
			return nil
		}
		return m.applyContextPressure(p)
	})
}
