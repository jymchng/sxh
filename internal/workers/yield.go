package workers

import "context"

// Yield gives the concurrency slot of the calling job back to the pool
// and returns a function that takes a slot again. A job calls it around
// a wait that does no work of its own (a parent agent waiting for a
// child execution), so the waited-for execution can run even when every
// slot is held by a waiting job:
//
//	resume := m.Yield(ctx)
//	... wait ...
//	resume()
//
// Only a running job (one that was granted a slot) may call Yield, and
// it must call resume exactly once before it returns. ctx is the job's
// context.
//
// resume blocks until a slot is free. When ctx is cancelled first it
// returns at once so the job can finish promptly; the slot accounting is
// then restored in the background as soon as there is room, which can
// let the bound be exceeded by that one finishing job for a moment.
func (m *Manager) Yield(ctx context.Context) (resume func()) {
	if ctx.Err() != nil {
		// A job cancelled while it was still queued never got a slot.
		return func() {}
	}
	select {
	case <-m.sem:
	default:
		return func() {} // nothing to give back
	}
	return func() {
		select {
		case m.sem <- struct{}{}:
		case <-ctx.Done():
			// The job's deferred release will take a token it does not
			// hold; put the matching one back when there is room.
			go func() { m.sem <- struct{}{} }()
		}
	}
}
