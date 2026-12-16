package agent

import (
	"context"
	"errors"
	"sync"

	"github.com/sxh-io/sxh/internal/providers"
)

// The early request while hooks hold the tools (OWN-046; Claude Code
// 2.1.337 `dh`): the model call is made at once, its stream is read
// while the held hooks run, and everything a client would see of it
// (deltas, thinking, tool starts, estimates) waits. When the hooks end,
// the reply is dropped if they added context, blocked or stopped the
// turn (Held.Resend), else what waited is published and the stream goes
// on as usual. A reply that ends first waits for the hooks too, so no
// tool of it runs before they end.

// errHeldResend: the held hooks spoke while the reply came; the call is
// made again.
var errHeldResend = errors.New("agent: held hooks changed the conversation; request sent again")

// holdGate holds back a model call's published events until the held
// hooks end. A nil *holdGate (no held hook runs) publishes at once.
type holdGate struct {
	held *Held
	// released: the hooks have ended (or the turn was cancelled).
	released bool
	queued   []func()
	// lastDelta is the payload of the last queued delta (nil when the
	// last queued publication is not one): the next delta of the same
	// stream merges into it (PERF-WIRE-13).
	lastDelta map[string]any
	lastType  string
	// pumps are the readers started for the attempts of the call.
	mu    sync.Mutex
	stops []func()
}

func newHoldGate(h *Held) *holdGate {
	if h == nil || h.Running == nil {
		return nil
	}
	return &holdGate{held: h}
}

// waiting reports whether the held hooks are still being waited for.
func (g *holdGate) waiting() bool { return g != nil && !g.released }

// publish runs f now, or once the hooks ended without speaking.
func (g *holdGate) publish(f func()) {
	if g.waiting() {
		g.queued = append(g.queued, f)
		g.lastDelta = nil
		return
	}
	f()
}

// publishDelta publishes a delta (payload d, published by f) now, or
// once the hooks ended. While they run, the deltas wait: a delta of the
// same stream as the last one waiting merges into it (its text appended;
// the merged delta keeps the first index), so the backlog is published
// as one delta per stream run, losing nothing (PERF-WIRE-13).
func (g *holdGate) publishDelta(typ string, d map[string]any, f func()) {
	if !g.waiting() {
		f()
		return
	}
	if last := g.lastDelta; last != nil && g.lastType == typ && sameDeltaStream(last, d) {
		last["delta"] = last["delta"].(string) + d["delta"].(string)
		return
	}
	g.queued = append(g.queued, f)
	g.lastDelta, g.lastType = d, typ
}

// sameDeltaStream reports whether two delta payloads are of one stream.
func sameDeltaStream(a, b map[string]any) bool {
	for _, k := range []string{"turn_id", "iteration", "item_id", "kind", "attempt"} {
		if a[k] != b[k] {
			return false
		}
	}
	_, ok := a["delta"].(string)
	_, ok2 := b["delta"].(string)
	return ok && ok2
}

// wait blocks until the held hooks end and reports whether the reply
// is dropped; when it is kept, what waited is published.
func (g *holdGate) wait(ctx context.Context) bool {
	select {
	case <-g.held.Running:
	case <-ctx.Done():
		g.released, g.queued = true, nil
		return false
	}
	return g.release()
}

// release is called once the hooks ended.
func (g *holdGate) release() bool {
	g.released = true
	queued := g.queued
	g.queued = nil
	if g.held.Resend != nil && g.held.Resend() {
		return true
	}
	for _, f := range queued {
		f()
	}
	return false
}

type pumped struct {
	ev  providers.StreamEvent
	err error
}

// pump returns the reader of a stream. While the hooks run, events are
// read on a goroutine so that their end is seen as soon as it comes:
// errHeldResend is returned then if the reply is dropped.
func (g *holdGate) pump(sctx context.Context, stream providers.Stream) func(ctx context.Context) (providers.StreamEvent, error) {
	if !g.waiting() {
		return stream.Next
	}
	ch := make(chan pumped)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			ev, err := stream.Next(sctx)
			select {
			case ch <- pumped{ev, err}:
			case <-sctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	g.mu.Lock()
	g.stops = append(g.stops, func() { <-done })
	g.mu.Unlock()
	return func(ctx context.Context) (providers.StreamEvent, error) {
		for g.waiting() {
			select {
			case p := <-ch:
				return p.ev, p.err
			case <-g.held.Running:
				if g.release() {
					return providers.StreamEvent{}, errHeldResend
				}
			case <-ctx.Done():
				return providers.StreamEvent{}, ctx.Err()
			}
		}
		select {
		case p := <-ch:
			return p.ev, p.err
		case <-ctx.Done():
			return providers.StreamEvent{}, ctx.Err()
		}
	}
}

// stop waits for the readers once their stream's context is cancelled,
// so that the stream is closed after its last read.
func (g *holdGate) stop() {
	if g == nil {
		return
	}
	g.mu.Lock()
	stops := g.stops
	g.stops = nil
	g.mu.Unlock()
	for _, s := range stops {
		s()
	}
}
