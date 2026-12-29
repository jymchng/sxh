package extmodule

import "time"

// SetReconnectWaits sets the waits between the tries of a failed server
// the model asks for, and returns the function that puts them back. Not
// for parallel tests.
func SetReconnectWaits(first, max time.Duration) (restore func()) {
	f, m := reconnectFirstWait, reconnectMaxWait
	reconnectFirstWait, reconnectMaxWait = first, max
	return func() { reconnectFirstWait, reconnectMaxWait = f, m }
}
