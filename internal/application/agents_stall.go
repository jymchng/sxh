package application

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Stall detection (HUB-03). A session's running turn is stalled when it
// has made no progress for agents.stall_after_seconds: no durable event
// of the session (session.stalled/unstalled excluded) and no live
// progress (stream deltas, tool output, agent progress, a child's
// subagent.progress). session.overview computes the flag on every read;
// stallLoop records the transitions as durable session.stalled /
// session.unstalled events so a hub on the global feed hears of them.

// stallMark is a stall recorded by stallLoop.
type stallMark struct {
	turnID string
	since  time.Time // the last progress before the stall
}

// touchProgress records live progress that is not an activity change.
func (m *AgentsModule) touchProgress(sessionID string) {
	m.mu.Lock()
	m.progressAt[sessionID] = time.Now()
	m.mu.Unlock()
}

// lastProgress is the newest of the session's last durable event and its
// live progress.
func (m *AgentsModule) lastProgress(sessionID string, lastEvent time.Time) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	last := lastEvent
	if a := m.activity[sessionID].at; a.After(last) {
		last = a
	}
	if p := m.progressAt[sessionID]; p.After(last) {
		last = p
	}
	return last
}

// stalledSince returns the last progress when the session's running turn
// has gone without progress for the threshold, else nil. The caller
// checks that the turn is RUNNING and waits on nobody.
func (m *AgentsModule) stalledSince(sessionID string, lastEvent, now time.Time) *time.Time {
	after := m.s.cfg.Agents.StallAfter()
	if after <= 0 {
		return nil
	}
	last := m.lastProgress(sessionID, lastEvent)
	if last.IsZero() || now.Sub(last) < after {
		return nil
	}
	return &last
}

// stallLoopPaused stops the loop's checks: a test that calls
// checkStalls with its own clock sets it, so the real-time check (which
// restarts the watchdog's timer while a tool runs) cannot interleave.
var stallLoopPaused atomic.Bool

// stallLoop checks the running sessions and records stall transitions.
func (m *AgentsModule) stallLoop() {
	defer m.wg.Done()
	// The loop also runs with stall detection off: it is the watchdog
	// of the background agents (agents_watchdog.go).
	every := 5 * time.Second
	if after := m.s.cfg.Agents.StallAfter(); after > 0 {
		every = min(max(after/4, 100*time.Millisecond), 5*time.Second)
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
			if stallLoopPaused.Load() {
				continue
			}
			m.checkStalls(m.ctx, time.Now())
		}
	}
}

// checkStalls records session.stalled for a running turn that crossed the
// threshold and session.unstalled for one that progressed again, one
// session.stalled per stall: the two events of a turn alternate. A mark
// whose turn is no longer running is dropped silently (the turn's own
// end event says what happened).
func (m *AgentsModule) checkStalls(ctx context.Context, now time.Time) {
	r := m.s.db.SQL()
	list, err := m.s.repos.Sessions.ListFilteredTx(ctx, r, sqlite.SessionFilter{Statuses: []string{session.Active.String()}})
	if err != nil {
		return
	}
	running := map[string]bool{}
	for _, s := range list {
		if s.CurrentTurnID == "" {
			continue
		}
		tr, err := m.s.repos.Turns.GetTx(ctx, r, s.CurrentTurnID)
		if err != nil || tr.Status != turn.Running {
			continue
		}
		running[s.ID] = true
		lastEvent, _, err := m.runs.LastEventTimeTx(ctx, r, s.ID)
		if err != nil {
			continue
		}
		if m.asyncAgentStalled(ctx, s, tr, lastEvent, now) {
			continue // the watchdog ends the agent's run
		}
		since := m.stalledSince(s.ID, lastEvent, now)
		m.mu.Lock()
		mark, marked := m.stalled[s.ID]
		m.mu.Unlock()
		switch {
		case since != nil && (!marked || mark.turnID != tr.ID || since.After(mark.since)):
			if marked && mark.turnID == tr.ID {
				// The turn progressed and stalled again between two
				// checks (a starved check loop, or a threshold shorter
				// than the check interval): record the progress first,
				// so session.stalled and session.unstalled alternate.
				_ = m.s.events.Durable(ctx, s.ID, event.SessionUnstalled, map[string]any{
					"session_id": s.ID, "turn_id": tr.ID,
					"stalled_ms": since.Sub(mark.since).Milliseconds(),
				})
			}
			m.mu.Lock()
			m.stalled[s.ID] = stallMark{turnID: tr.ID, since: *since}
			m.mu.Unlock()
			_ = m.s.events.Durable(ctx, s.ID, event.SessionStalled, map[string]any{
				"session_id": s.ID, "turn_id": tr.ID, "since": since.UTC(),
				"stalled_ms": now.Sub(*since).Milliseconds(), "activity": m.liveActivity(s.ID),
			})
		case since == nil && marked && mark.turnID == tr.ID:
			m.mu.Lock()
			delete(m.stalled, s.ID)
			m.mu.Unlock()
			_ = m.s.events.Durable(ctx, s.ID, event.SessionUnstalled, map[string]any{
				"session_id": s.ID, "turn_id": tr.ID,
				"stalled_ms": m.lastProgress(s.ID, lastEvent).Sub(mark.since).Milliseconds(),
			})
		}
	}
	m.mu.Lock()
	for id := range m.stalled {
		if !running[id] {
			delete(m.stalled, id)
		}
	}
	for id := range m.watchdogFired {
		if !running[id] && now.Sub(m.watchdogFired[id].at) > time.Minute {
			delete(m.watchdogFired, id) // finishRun did not take it
		}
	}
	for id := range m.progressAt {
		if !running[id] {
			delete(m.progressAt, id)
		}
	}
	m.mu.Unlock()
}
