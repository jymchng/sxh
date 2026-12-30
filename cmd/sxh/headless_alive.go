package main

import (
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code 2.1.358 writes {"type":"keep_alive"} on standard output
// while a run whose input was a stream goes on for background work after
// the host closed that input (live, 2026-12-30, thirteen runs of 100 s
// and more): 30 s after the message whose turn began the work, then
// 30 s after the last such line. Other lines do not put it off, turns of
// notifications and later messages of the host included. None comes
// while a turn runs or while the input is open: a line that fell due
// meanwhile is written as soon as the turn has ended and the input is
// closed. Nothing of the kind is written in print mode without an
// input stream, while a turn runs alone, or when nothing is waited for.

// keepAliveEvery is the time between two keep_alive lines.
var keepAliveEvery = 30 * time.Second

// aliveFrom starts the clock at a message of the host, unless
// background work still runs: then the clock of the message that began
// it goes on.
func (r headlessRun) aliveFrom(w *bgWait, s *state.Session) {
	if r.sdk == nil || r.cc == nil {
		return
	}
	now := time.Now()
	if items, _ := w.bgWork(s, now); len(items) == 0 || r.cc.aliveAt.IsZero() {
		r.cc.aliveAt = now
	}
}

// aliveDue is ready when a keep_alive line is due; nil (never ready)
// while none can be.
func (r headlessRun) aliveDue(w *bgWait, s *state.Session) <-chan time.Time {
	if !r.idle || !w.active || r.cc == nil || r.cc.aliveAt.IsZero() || !r.sdk.inputClosed() {
		return nil
	}
	now := time.Now()
	if items, _ := w.bgWork(s, now); len(items) == 0 {
		return nil
	}
	return time.After(r.cc.aliveAt.Add(keepAliveEvery).Sub(now))
}

// keepAlive writes the line.
func (r headlessRun) keepAlive() {
	r.cc.aliveAt = time.Now()
	r.sdk.write(map[string]any{"type": "keep_alive"})
}

// inputClosed reports whether the host closed the input.
func (c *sdkCtl) inputClosed() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.eof
}
