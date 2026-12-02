package runtime

import (
	"context"

	"github.com/sxh-io/sxh/internal/actor/lifecycle"
	"github.com/sxh-io/sxh/internal/actor/mailbox"
	"github.com/sxh-io/sxh/internal/actor/message"
)

// Ref is an opaque handle to a live actor. References do not expose actor
// internals and become invalid (ErrNotFound) once the actor terminates.
type Ref struct {
	e    *Engine
	id   string
	kind string
}

// ID returns the actor identity.
func (r *Ref) ID() string { return r.id }

// Kind returns the actor kind tag.
func (r *Ref) Kind() string { return r.kind }

func (r *Ref) entry() *entry {
	r.e.mu.RLock()
	defer r.e.mu.RUnlock()
	return r.e.entries[r.id]
}

// Tell submits a message fire-and-forget. Delivery follows the mailbox
// policy (block backpressure, fail, or drop) and honours ctx.
func (r *Ref) Tell(ctx context.Context, msg message.Message) error {
	ent := r.entry()
	if ent == nil {
		return ErrNotFound
	}
	return ent.mb.Enqueue(ctx, msg)
}

// Ask submits a correlated request and waits for the single response.
// Returns (value, nil) on success, (nil, handlerErr) when the handler
// failed, (nil, message.ErrNotHandled) for silent handlers, and
// (nil, ctx.Err()) when ctx expires or is cancelled first. If the actor
// terminates before responding, the error is message.ErrActorStopped.
// No goroutines are created by Ask; a cancelled caller never leaks.
func (r *Ref) Ask(ctx context.Context, payload message.Message) (any, error) {
	ent := r.entry()
	if ent == nil {
		return nil, ErrNotFound
	}
	req := message.NewRequest(payload)
	if err := r.e.trackPending(ent, req); err != nil {
		return nil, err
	}
	defer r.e.untrackPending(ent, req.ID)

	if err := ent.mb.Enqueue(ctx, req); err != nil {
		return nil, err
	}
	select {
	case resp, ok := <-req.Wait():
		if !ok {
			return nil, message.ErrActorStopped
		}
		if resp.Err != nil {
			return nil, resp.Err
		}
		return resp.Value, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Stop gracefully terminates the actor: no new messages are accepted,
// queued messages are processed, OnStop hooks run, and pending requests
// receive message.ErrActorStopped. Stop is idempotent: stopping an actor
// that has already terminated (or is already stopping) returns nil.
func (r *Ref) Stop(ctx context.Context) error {
	ent := r.entry()
	if ent == nil {
		return nil // already terminated and finalised
	}
	ent.mu.Lock()
	if ent.state.Terminal() || ent.state == lifecycle.Stopping {
		ent.mu.Unlock()
		return nil
	}
	r.e.transitionLocked(ent, lifecycle.Stopping, "stop requested")
	ent.mb.Close()
	ent.mu.Unlock()

	select {
	case <-ent.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// State returns the actor's current lifecycle state.
func (r *Ref) State() lifecycle.State {
	ent := r.entry()
	if ent == nil {
		return lifecycle.Stopped
	}
	ent.mu.Lock()
	defer ent.mu.Unlock()
	return ent.state
}

// Mailbox exposes the underlying mailbox for stats; internal use only.
func (r *Ref) Mailbox() *mailbox.Mailbox {
	ent := r.entry()
	if ent == nil {
		return nil
	}
	return ent.mb
}
