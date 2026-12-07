package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Wake-ups and the interrupt keys (BG-32), as Claude Code 2.1.337
// (docs/cc-parity/goal-deferral.md "Wake-ups, check-ins and the
// interrupt"):
//
//   - Esc or Ctrl+C on a running turn stops it and cancels the session's
//     pending wake-ups (the daemon does both for turn.cancel);
//   - Esc on the idle session with an empty composer cancels them
//     (schedule.wakeups.cancel), unless the press repeats one that just
//     did something (within a second): then the wake-up is kept and the
//     notice says how to stop it;
//   - Ctrl+C on the idle session cancels them first, draft or not (the
//     draft stays, and exit is not armed);
//   - the notice `Pending wakeup cancelled` shows for 8 s.
//
// Goal check-ins and the other schedules (/loop <interval>, cron) are
// not touched by an interrupt.
const (
	wakeupCancelledText = "Pending wakeup cancelled"
	wakeupCancelledFor  = 8 * time.Second
	// repeatPress: Claude Code's pvo, a press this soon after one that
	// acted is a repeat.
	repeatPress   = time.Second
	wakeupKeptFor = 3 * time.Second
)

// stopKeys remembers when Esc or Ctrl+C last acted and last repeated.
type stopKeys struct {
	actedAt, repeatAt time.Time
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type == "schedule.wakeups_cancelled" {
			m.toasts.Show(wakeupCancelledText, m.now, wakeupCancelledFor)
		}
		return nil
	})
}

// noteStopKey records an Esc or Ctrl+C that acted (stopped a turn,
// cleared or offered to clear the draft, cancelled a wake-up).
func (m *Model) noteStopKey() { feature[stopKeys](m, "stop.keys").actedAt = m.now }

// pendingWakeup reports a wake-up the agent set that has not fired.
func (m *Model) pendingWakeup() bool {
	if !m.gate(string(daemonlink.GateWakeupInterrupt)) || !m.o.Role.CanSubmit() {
		return false
	}
	for _, sc := range m.s.Background().Schedules() {
		if sc.Live() && sc.Kind == "once" && sc.CreatedBy == "agent" {
			return true
		}
	}
	return false
}

// cancelWakeups asks the daemon to cancel the pending wake-ups; its
// schedule.wakeups_cancelled event shows the notice.
func (m *Model) cancelWakeups() tea.Cmd {
	m.noteStopKey()
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return m.rpc("schedule.wakeups.cancel", sid, func() (any, error) {
		return nil, link.Call(ctx, "schedule.wakeups.cancel", map[string]any{"session_id": sid}, nil)
	})
}

// escWakeup is Esc on the idle session with an empty composer and a
// pending wake-up.
func (m *Model) escWakeup() (tea.Cmd, bool) {
	if !m.comp.Empty() || m.s.ActiveTurn() != nil || !m.pendingWakeup() {
		return nil, false
	}
	st := feature[stopKeys](m, "stop.keys")
	recent := func(t time.Time) bool { return !t.IsZero() && m.now.Sub(t) < repeatPress }
	if recent(st.actedAt) || recent(st.repeatAt) {
		st.repeatAt = m.now
		m.toasts.Show("/loop kept "+m.g.Sep+" pause, then Esc to stop it", m.now, wakeupKeptFor)
		return nil, true
	}
	return m.cancelWakeups(), true
}

// ctrlCWakeup is Ctrl+C on the idle session with a pending wake-up.
func (m *Model) ctrlCWakeup() (tea.Cmd, bool) {
	if m.s.ActiveTurn() != nil || !m.pendingWakeup() {
		return nil, false
	}
	return m.cancelWakeups(), true
}
