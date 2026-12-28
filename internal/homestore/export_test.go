package homestore

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/events"
)

// SetJobTimings shortens the timings of the state classifier for a test
// and returns the function that restores them.
func SetJobTimings(tick, midFirst, midMax time.Duration) (restore func()) {
	t, f, x := jobTick, jobMidFirst, jobMidMax
	jobTick, jobMidFirst, jobMidMax = tick, midFirst, midMax
	return func() { jobTick, jobMidFirst, jobMidMax = t, f, x }
}

// EnableReference makes every pass also write the reference view: what
// a pass wrote before PERF-DMN-14 (every query, every hash), into files
// ending in ".ref", from the same database state (the transcript golden
// test).
func (m *Module) EnableReference() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.shadow = newView(true, ".ref")
	m.hold = m.app.DB().HoldWrites
}

// OnEvent delivers an event to the module as the event feed does.
func (m *Module) OnEvent(ctx context.Context, typ, sessionID string) {
	m.onEvent(ctx, events.Envelope{Type: typ, SessionID: sessionID})
}
