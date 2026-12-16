//go:build !linux

package facts

// newWatcher: no watch on this system; the cache asks the file system
// every time.
func newWatcher() watcher { return nil }
