package jsrt

import (
	"sync"
	"time"
)

// Budget is a pausable "own time" clock: it counts down while running,
// stands still while paused (Pause nests), and calls onExpire once when
// it runs out. A zero limit never expires. Safe from any goroutine.
type Budget struct {
	mu       sync.Mutex
	limit    time.Duration
	used     time.Duration
	since    time.Time
	paused   int
	stopped  bool
	expired  bool
	timer    *time.Timer
	onExpire func()
	now      func() time.Time
}

// NewBudget starts a budget of limit.
func NewBudget(limit time.Duration, onExpire func()) *Budget {
	b := &Budget{limit: limit, onExpire: onExpire, now: time.Now}
	b.since = b.now()
	b.arm()
	return b
}

func (b *Budget) arm() {
	if b.limit <= 0 || b.stopped || b.expired || b.paused > 0 {
		return
	}
	left := b.limit - b.used
	if left < 0 {
		left = 0
	}
	b.timer = time.AfterFunc(left, b.fire)
}

func (b *Budget) fire() {
	b.mu.Lock()
	if b.stopped || b.expired || b.paused > 0 {
		b.mu.Unlock()
		return
	}
	b.used += b.now().Sub(b.since)
	b.since = b.now()
	if b.used < b.limit {
		b.arm()
		b.mu.Unlock()
		return
	}
	b.expired = true
	f := b.onExpire
	b.mu.Unlock()
	if f != nil {
		f()
	}
}

// Pause stops the clock until the matching Resume.
func (b *Budget) Pause() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused == 0 && !b.stopped {
		b.used += b.now().Sub(b.since)
		if b.timer != nil {
			b.timer.Stop()
			b.timer = nil
		}
	}
	b.paused++
}

// Resume restarts the clock a Pause stopped.
func (b *Budget) Resume() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused == 0 {
		return
	}
	b.paused--
	if b.paused == 0 && !b.stopped {
		b.since = b.now()
		b.arm()
	}
}

// Stop ends the budget: it never expires after.
func (b *Budget) Stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.stopped && b.paused == 0 {
		b.used += b.now().Sub(b.since)
	}
	b.stopped = true
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
}

// Expired reports whether the budget ran out.
func (b *Budget) Expired() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.expired
}

// Limit is the whole budget (0: unmetered).
func (b *Budget) Limit() time.Duration { return b.limit }

// Used is the own time counted so far.
func (b *Budget) Used() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	u := b.used
	if b.paused == 0 && !b.stopped {
		u += b.now().Sub(b.since)
	}
	return u
}

// Remaining is what is left, never below 0; -1 when unmetered.
func (b *Budget) Remaining() time.Duration {
	if b.limit <= 0 {
		return -1
	}
	r := b.limit - b.Used()
	if r < 0 {
		return 0
	}
	return r
}
