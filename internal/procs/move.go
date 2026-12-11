package procs

import (
	"context"
	"sort"
)

// Moved events: the process or monitor left the session for another
// (Claude Code's /clear: background tasks are process state and stay).
const (
	EventProcessMoved = "process.moved"
	EventMonitorMoved = "monitor.moved"
)

// SessionMover is implemented by a Store that can give a record another
// session. MoveProcess commits fromEvs on the old session and toEvs on
// the new one, in that order.
type SessionMover interface {
	MoveProcess(ctx context.Context, p *Process, from string, fromEvs, toEvs []Event) error
	MoveMonitor(ctx context.Context, mon *Monitor, from string, fromEvs, toEvs []Event) error
}

// MoveSession moves the running background processes and the active
// monitors of session from to session to, as Claude Code 2.1.341 keeps
// them across /clear ("1 shell · ↓ to manage" stays): output, the exit
// and the task notification then belong to the new session. Foreground
// runs stay. It returns how many processes and monitors moved; nothing
// moves when the store cannot move records.
func (m *Manager) MoveSession(ctx context.Context, from, to string) (procsMoved, monsMoved int) {
	mv, ok := m.deps.Store.(SessionMover)
	if !ok || from == "" || to == "" || from == to {
		return 0, 0
	}
	m.mu.Lock()
	var ps []*proc
	for _, p := range m.live {
		p.mu.Lock()
		if p.managed && p.fg == nil && p.rec.SessionID == from && !p.rec.Status.Terminal() {
			ps = append(ps, p)
		}
		p.mu.Unlock()
	}
	m.mu.Unlock()
	sort.Slice(ps, func(i, j int) bool { return ps[i].rec.ID < ps[j].rec.ID })
	for _, p := range ps {
		p.mu.Lock()
		if p.rec.SessionID != from || p.rec.Status.Terminal() {
			p.mu.Unlock()
			continue
		}
		rec := p.rec
		rec.SessionID = to
		gone := map[string]any{"process_id": rec.ID, "session_id": from, "to_session_id": to}
		if err := mv.MoveProcess(ctx, &rec, from, []Event{{Type: EventProcessMoved, Payload: gone}},
			[]Event{{Type: EventProcessStarted, Payload: movedPayload(startedPayload(rec), from)}}); err != nil {
			p.mu.Unlock()
			m.log.Warn("procs: move process", "process", rec.ID, "to", to, "err", err)
			continue
		}
		p.rec.SessionID = to
		p.mu.Unlock()
		procsMoved++
	}
	for _, rt := range m.activeMonitors(from) {
		rt.mu.Lock()
		if rt.rec.SessionID != from {
			rt.mu.Unlock()
			continue
		}
		rec := rt.rec
		rec.SessionID = to
		gone := map[string]any{"monitor_id": rec.ID, "session_id": from, "to_session_id": to}
		if err := mv.MoveMonitor(ctx, &rec, from, []Event{{Type: EventMonitorMoved, Payload: gone}},
			[]Event{{Type: EventMonitorStarted, Payload: movedPayload(monitorStartedPayload(rec), from)}}); err != nil {
			rt.mu.Unlock()
			m.log.Warn("procs: move monitor", "monitor", rec.ID, "to", to, "err", err)
			continue
		}
		rt.rec.SessionID = to
		rt.mu.Unlock()
		monsMoved++
	}
	return procsMoved, monsMoved
}

func movedPayload(p map[string]any, from string) map[string]any {
	p["moved_from_session_id"] = from
	return p
}
