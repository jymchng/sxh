package application

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// The stall watchdog of background agents, as Claude Code 2.1.337 runs
// one per async agent (VMe, yia): a timer that every piece of progress
// of the agent restarts. When it fires while a tool call is in flight
// it starts again; otherwise the agent is aborted and its run fails
// with "Agent stalled: no progress for <N>s (stream watchdog did not
// recover)", which the parent reads in the agent's <task-notification>
// (status failed).
//
// The time is CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS of the agent's
// environment (an integer of 1 to 2147483647 milliseconds), else the
// stream idle time (CLAUDE_STREAM_IDLE_TIMEOUT_MS, at least 300 s) plus
// 300 s: 600 s by default. sxh checks from stallLoop, so the abort
// comes up to one check interval (at most 5 s) after the time.
const (
	envAsyncAgentStallTimeout = "CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS"
	asyncAgentStallMax        = math.MaxInt32     // $u
	asyncAgentStallMargin     = 300 * time.Second // Hu
	asyncAgentStreamIdleFloor = 300 * time.Second // om
	envStreamIdleTimeout      = "CLAUDE_STREAM_IDLE_TIMEOUT_MS"
)

// watchdogMark is a background agent the watchdog aborted.
type watchdogMark struct {
	turnID string
	text   string // the run's error
	at     time.Time
}

// asyncAgentStallTimeout is yia() for a session's environment.
func asyncAgentStallTimeout(lookup netx.Lookup) time.Duration {
	lookup = netx.Aliased(lookup)
	if n, ok := EnvInt(lookup, envAsyncAgentStallTimeout, 1, asyncAgentStallMax); ok {
		return time.Duration(n) * time.Millisecond
	}
	idle := asyncAgentStreamIdleFloor
	if d, ok := netx.Millis(lookup, envStreamIdleTimeout); ok && d > idle {
		idle = d
	}
	return min(idle+asyncAgentStallMargin, asyncAgentStallMax*time.Millisecond)
}

// AsyncAgentStallText is the error of a run the watchdog ended.
func AsyncAgentStallText(timeout time.Duration) string {
	return fmt.Sprintf("Agent stalled: no progress for %ds (stream watchdog did not recover)", int(math.Round(timeout.Seconds())))
}

// toolInFlight reports whether the session's last live activity is a
// tool call (running, printing or waiting for an approval).
func (m *AgentsModule) toolInFlight(sessionID, turnID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.activity[sessionID]
	if a.turn != "" && a.turn != turnID {
		return false
	}
	switch a.phase {
	case "tool_call", "tool_output", "awaiting_approval":
		return true
	}
	return false
}

// asyncAgentStalled runs the watchdog for one running turn: it reports
// whether the turn is a background agent's that made no progress for
// the stall time, and then ends the run.
func (m *AgentsModule) asyncAgentStalled(ctx context.Context, s *session.Session, tr *turn.Turn, lastEvent, now time.Time) bool {
	if s.Kind != session.KindSubagent {
		return false
	}
	run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), s.ID)
	if err != nil || !run.Background || run.Status != sqlite.RunRunning {
		return false
	}
	m.mu.Lock()
	mark, fired := m.watchdogFired[s.ID]
	m.mu.Unlock()
	if fired && mark.turnID == tr.ID {
		return true // already aborting
	}
	timeout := asyncAgentStallTimeout(m.s.SessionEnvLookup(ctx, s.ID))
	last := m.lastProgress(s.ID, lastEvent)
	if last.IsZero() || now.Sub(last) < timeout {
		return false
	}
	if m.toolInFlight(s.ID, tr.ID) {
		m.s.log.Debug(fmt.Sprintf("[AsyncAgent %s] stall watchdog deferred — tool(s) in flight", s.ID))
		m.touchProgress(s.ID) // the timer starts again
		return false
	}
	text := AsyncAgentStallText(timeout)
	m.s.log.Error(fmt.Sprintf("[AsyncAgent %s] stall watchdog fired after %dms with no progress; aborting", s.ID, timeout.Milliseconds()))
	m.mu.Lock()
	m.watchdogFired[s.ID] = watchdogMark{turnID: tr.ID, text: text, at: now}
	m.mu.Unlock()
	childID, turnID := s.ID, tr.ID
	m.goAsync(func(actx context.Context) {
		if _, err := m.s.TurnCancel(actx, childID, turnID); err != nil {
			m.s.log.Warn("agents: stall watchdog could not stop the agent", "child", childID, "err", err)
		}
	})
	return true
}

// takeWatchdog returns the error of a run the watchdog ended ("" when
// it did not end this turn).
func (m *AgentsModule) takeWatchdog(childID, turnID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	mark, ok := m.watchdogFired[childID]
	if !ok || mark.turnID != turnID {
		return ""
	}
	delete(m.watchdogFired, childID)
	return mark.text
}
