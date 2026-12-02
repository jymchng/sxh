package fake

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// GateDirEnv names the environment variable holding the file-gate
// directory used by out-of-process tests. When it is set (it is read each
// time a stream parks), a parked gate <name> is also released once the
// file $SXH_FAKE_GATE_DIR/<name> exists, and the fake creates
// $SXH_FAKE_GATE_DIR/<name>.held while a stream is parked on it.
const GateDirEnv = "SXH_FAKE_GATE_DIR"

// gatePoll is the file-gate polling interval.
const gatePoll = 10 * time.Millisecond

// gateSet tracks named gates. Releases are sticky: once a gate is
// released every later hold on it passes immediately.
type gateSet struct {
	mu       sync.Mutex
	released map[string]bool
	all      bool
	parked   map[string]int
	notify   chan struct{} // closed and replaced on every state change
}

func newGateSet() *gateSet {
	return &gateSet{released: map[string]bool{}, parked: map[string]int{}, notify: make(chan struct{})}
}

func (g *gateSet) broadcastLocked() {
	close(g.notify)
	g.notify = make(chan struct{})
}

func (g *gateSet) release(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.released[name] = true
	g.broadcastLocked()
}

func (g *gateSet) releaseAll() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.all = true
	g.broadcastLocked()
}

func (g *gateSet) isReleasedLocked(name string) bool { return g.all || g.released[name] }

// hold parks the caller on gate name until it is released (in-process or
// through the gate file), ctx is cancelled or done is closed.
func (g *gateSet) hold(ctx context.Context, done <-chan struct{}, name string) error {
	g.mu.Lock()
	if g.isReleasedLocked(name) {
		g.mu.Unlock()
		return nil
	}
	g.parked[name]++
	g.broadcastLocked()
	g.mu.Unlock()

	dir := os.Getenv(GateDirEnv)
	heldFile := ""
	if dir != "" {
		heldFile = filepath.Join(dir, name+".held")
		_ = os.WriteFile(heldFile, []byte("held\n"), 0o644)
	}
	defer func() {
		if heldFile != "" {
			_ = os.Remove(heldFile)
		}
		g.mu.Lock()
		g.parked[name]--
		g.broadcastLocked()
		g.mu.Unlock()
	}()

	var tick <-chan time.Time
	if dir != "" {
		t := time.NewTicker(gatePoll)
		defer t.Stop()
		tick = t.C
	}
	for {
		g.mu.Lock()
		if g.isReleasedLocked(name) {
			g.mu.Unlock()
			return nil
		}
		ch := g.notify
		g.mu.Unlock()
		if dir != "" {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				return nil
			}
		}
		select {
		case <-ch:
		case <-tick:
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return errStreamClosedDuringHold
		}
	}
}

// waitHeld blocks until at least one stream is parked on gate name.
func (g *gateSet) waitHeld(ctx context.Context, name string) error {
	for {
		g.mu.Lock()
		if g.parked[name] > 0 {
			g.mu.Unlock()
			return nil
		}
		ch := g.notify
		g.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Release opens gate name. Releases are sticky: streams that reach the
// gate later pass without parking.
func (f *Fake) Release(name string) { f.gates.release(name) }

// ReleaseAll opens every gate, including gates reached in the future.
func (f *Fake) ReleaseAll() { f.gates.releaseAll() }

// WaitHeld blocks until a stream is parked on gate name (or ctx ends).
// Tests use it to know a stream is frozen mid-flight without sleeping.
func (f *Fake) WaitHeld(ctx context.Context, name string) error {
	return f.gates.waitHeld(ctx, name)
}
