package history

import (
	"time"

	"github.com/sxh-io/sxh/internal/providers"
)

// SetIdleClock replaces the clock and the timer of idle compaction and
// the cache lifetime check (the fake provider sends no cache
// breakpoints); the returned func restores them.
func SetIdleClock(now func() time.Time, after func(time.Duration, func()) *time.Timer, ttl func(providers.Provider) (time.Duration, bool)) func() {
	n, a, c := idleNow, idleAfter, cacheTTLOverride
	idleNow, idleAfter, cacheTTLOverride = now, after, ttl
	return func() { idleNow, idleAfter, cacheTTLOverride = n, a, c }
}

// CacheTTL exposes the main conversation's cache lifetime resolution.

// SetContextPreviewFresh makes session.context build its request preview
// anew at every call (PERF-DMN-07 equality test); the returned func
// restores the cache.
func SetContextPreviewFresh(v bool) func() {
	old := contextPreviewFresh
	contextPreviewFresh = v
	return func() { contextPreviewFresh = old }
}
