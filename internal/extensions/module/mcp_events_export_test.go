package extmodule

import "time"

// Shorter MCP events timings for the tests of this package.
func init() {
	eventsPollFloor = 50 * time.Millisecond
	eventsWatch = 200 * time.Millisecond
	eventsRetry = 20 * time.Millisecond
	eventsFullGrace = time.Second
}
