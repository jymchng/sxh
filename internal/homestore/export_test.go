package homestore

import "time"

// SetJobTimings shortens the timings of the state classifier for a test
// and returns the function that restores them.
func SetJobTimings(tick, midFirst, midMax time.Duration) (restore func()) {
	t, f, x := jobTick, jobMidFirst, jobMidMax
	jobTick, jobMidFirst, jobMidMax = tick, midFirst, midMax
	return func() { jobTick, jobMidFirst, jobMidMax = t, f, x }
}
