package daemonlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/pkg/client"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// subscribeBuffer is large because the SDK drops events silently when its
// channel is full (audit B14b); gaps are still detected and backfilled.
const subscribeBuffer = 4096

// maxBatchBytes bounds one coalesced batch (design §7.3: 16 ms or 32 KiB).
const maxBatchBytes = 32 << 10

func randFloat() float64 { return rand.Float64() }

// Stream implements Link.Stream (see the interface doc).
//
// A lost connection is first retried quietly (Options.Quiet): a daemon
// restart closes every connection for a moment while its sockets stay,
// and the stream resumes on the same paths from its cursor without the
// UI showing anything (ConnMsg{Resumed}). Only an outage longer than
// that is reported (ConnReconnecting, then ConnConnected).
func (l *Client) Stream(ctx context.Context, sessionID string, after int64, out Sender) error {
	cursor := after
	attempt := 0
	var lastErr error
	var downSince time.Time // zero while connected
	announced := false      // ConnReconnecting sent for this outage
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		l.reopenSession(ctx, sessionID)
		c, err := l.connFor(sessionID)
		if errors.Is(err, client.ErrClosed) {
			return err
		}
		if err != nil {
			if downSince.IsZero() {
				downSince = time.Now()
			}
			wait := quietRetry
			if time.Since(downSince) >= l.opts.Quiet {
				attempt++
				wait = l.opts.Backoff(attempt)
				announced = true
				out.Send(ConnMsg{SessionID: sessionID, State: state.ConnReconnecting, Err: lastErr, RetryIn: wait, Attempt: attempt})
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
			if err := l.redial(ctx); err != nil {
				lastErr = err
				continue
			}
			continue
		}
		stream, err := c.Subscribe(ctx, sessionID, cursor, subscribeBuffer)
		if err != nil {
			lastErr = translate("events.subscribe", err)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if downSince.IsZero() {
				downSince = time.Now()
			}
			l.markDown(c)
			continue
		}
		switch {
		case downSince.IsZero() || announced:
			out.Send(ConnMsg{SessionID: sessionID, State: state.ConnConnected})
		default:
			// Back within the quiet window: nothing was shown.
			out.Send(ConnMsg{SessionID: sessionID, State: state.ConnConnected, Resumed: true})
		}
		attempt, downSince, announced = 0, time.Time{}, false
		cursor, lastErr = l.pump(ctx, c, stream, sessionID, cursor, out)
		if ctx.Err() != nil {
			// A cancelled stream (the view moved to another session) ends
			// its own subscription only: the connection is shared with the
			// next stream and every call, and closing it made them fail
			// and reconnect.
			go stream.Unsubscribe()
			return ctx.Err()
		}
		l.markDown(c) // also closes the SDK stream (Client.Close closes subscriptions)
		downSince = time.Now()
		if lastErr == nil {
			lastErr = ErrDisconnected
		}
	}
}

// pump forwards one subscription until the connection dies or ctx ends,
// returning the last durable sequence delivered.
func (l *Client) pump(ctx context.Context, c *client.Client, stream *client.EventStream, sessionID string, cursor int64, out Sender) (int64, error) {
	dead := make(chan error, 1)
	hbCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go heartbeat(hbCtx, c, l.opts.Heartbeat, dead)

	for {
		var env events.Envelope
		var ok bool
		select {
		case <-ctx.Done():
			return cursor, ctx.Err()
		case err := <-dead:
			return cursor, err
		case env, ok = <-stream.C:
			if !ok {
				return cursor, ErrDisconnected
			}
		}
		b := &batch{}
		var err error
		cursor, err = l.add(ctx, c, sessionID, b, env, cursor, out)
		if err != nil {
			return cursor, err
		}
		timer := time.NewTimer(l.opts.Coalesce)
	collect:
		for b.bytes < maxBatchBytes {
			select {
			case env, ok = <-stream.C:
				if !ok {
					timer.Stop()
					b.flush(out, sessionID, false)
					return cursor, ErrDisconnected
				}
				if cursor, err = l.add(ctx, c, sessionID, b, env, cursor, out); err != nil {
					timer.Stop()
					b.flush(out, sessionID, false)
					return cursor, err
				}
			case <-timer.C:
				break collect
			case <-ctx.Done():
				timer.Stop()
				return cursor, ctx.Err()
			}
		}
		timer.Stop()
		b.flush(out, sessionID, false)
	}
}

func heartbeat(ctx context.Context, c *client.Client, every time.Duration, dead chan<- error) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		hctx, cancel := context.WithTimeout(ctx, 5*time.Second+every)
		_, err := c.Health(hctx)
		cancel()
		if err != nil && ctx.Err() == nil {
			select {
			case dead <- translate("runtime.health", err):
			default:
			}
			return
		}
	}
}

// batch accumulates events for one p.Send, merging consecutive deltas.
type batch struct {
	events []state.Event
	bytes  int
}

func (b *batch) flush(out Sender, sessionID string, replay bool) {
	if len(b.events) == 0 {
		return
	}
	out.Send(EventsMsg{SessionID: sessionID, Events: b.events, Replay: replay})
	b.events = nil
	b.bytes = 0
}

// add appends env (durable: gap-checked, backfilled, enriched; ephemeral:
// coalesced) and returns the new cursor.
func (l *Client) add(ctx context.Context, c *client.Client, sessionID string, b *batch, env events.Envelope, cursor int64, out Sender) (int64, error) {
	now := time.Now()
	if env.Sequence <= 0 {
		b.appendEphemeral(state.Event{Envelope: env, Received: now})
		return cursor, nil
	}
	if env.Sequence <= cursor {
		return cursor, nil // duplicate (replay-to-live overlap)
	}
	if env.Sequence > cursor+1 {
		filled, err := l.backfill(ctx, c, sessionID, cursor, env.Sequence-1, b)
		if err != nil {
			out.Send(GapMsg{SessionID: sessionID, After: filled, Got: env.Sequence, Err: err})
		}
	}
	ev := state.Event{Envelope: env, Received: now}
	l.enrich(ctx, c, &ev)
	b.events = append(b.events, ev)
	b.bytes += len(env.Payload)
	return env.Sequence, nil
}

// backfill fetches durable events (after, upto] with events.replay pages
// and appends them enriched. It returns the last sequence obtained.
func (l *Client) backfill(ctx context.Context, c *client.Client, sessionID string, after, upto int64, b *batch) (int64, error) {
	cur := after
	for cur < upto {
		var page struct {
			Events []events.Envelope `json:"events"`
		}
		rctx, cancel := context.WithTimeout(ctx, l.opts.RPCTimeout)
		err := c.Do(rctx, "events.replay", map[string]any{"session_id": sessionID, "after": cur, "limit": 256}, &page)
		cancel()
		if err != nil {
			return cur, translate("events.replay", err)
		}
		progressed := false
		for _, env := range page.Events {
			if env.Sequence <= cur || env.Sequence > upto {
				continue
			}
			ev := state.Event{Envelope: env, Received: time.Now()}
			l.enrich(ctx, c, &ev)
			b.events = append(b.events, ev)
			b.bytes += len(env.Payload)
			cur = env.Sequence
			progressed = true
		}
		if !progressed {
			return cur, fmt.Errorf("events %d..%d are not available from sxh-daemon", cur+1, upto)
		}
	}
	return cur, nil
}

// enrich fetches the records the reducer needs (message.created has no
// content; turn and approval events lack the input/timestamps). Failures
// leave the event as is; the reducer then records a Missing stub.
func (l *Client) enrich(ctx context.Context, c *client.Client, ev *state.Event) {
	rctx, cancel := context.WithTimeout(ctx, l.opts.RPCTimeout)
	defer cancel()
	switch ev.Type {
	case "message.created", "message.updated":
		var p struct {
			ItemID string `json:"item_id"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.ItemID != "" {
			var it state.Item
			if c.Do(rctx, "conversation.get", map[string]any{"item_id": p.ItemID}, &it) == nil && it.ID != "" {
				ev.Item = &it
			}
		}
	case "turn.started", "turn.queued":
		var p struct {
			TurnID string `json:"turn_id"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.TurnID != "" {
			var t state.Turn
			if c.Do(rctx, "turn.get", map[string]any{"session_id": ev.SessionID, "turn_id": p.TurnID}, &t) == nil && t.ID != "" {
				ev.Turn = &t
			}
		}
	case "permission.requested":
		var p struct {
			ApprovalID string `json:"approval_id"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.ApprovalID != "" {
			var a state.Approval
			if c.Do(rctx, "permission.get", map[string]any{"approval_id": p.ApprovalID}, &a) == nil && a.ID != "" {
				ev.Approval = &a
			}
		}
	}
}

// coalesceKey returns the merge key for streaming deltas ("" = never merge).
func coalesceKey(ev state.Event) (key, field string) {
	var p struct {
		TurnID string `json:"turn_id"`
		CallID string `json:"call_id"`
		ItemID string `json:"item_id"`
		Kind   string `json:"kind"`
		Stream string `json:"stream"`
	}
	if json.Unmarshal(ev.Payload, &p) != nil {
		return "", ""
	}
	switch ev.Type {
	case "message.delta":
		return "md|" + p.TurnID + "|" + p.ItemID + "|" + p.Kind, "delta"
	case "agent.thinking":
		return "th|" + p.TurnID, "delta"
	case "tool.output":
		return "to|" + p.CallID + "|" + p.Stream, "chunk"
	case "process.output":
		return "po|" + p.CallID + "|" + p.Stream, "chunk"
	}
	return "", ""
}

// appendEphemeral appends ev, merging it into the previous event when both
// are deltas of the same stream (order is preserved: only adjacent events
// merge).
func (b *batch) appendEphemeral(ev state.Event) {
	b.bytes += len(ev.Payload)
	key, field := coalesceKey(ev)
	if key != "" && len(b.events) > 0 {
		last := &b.events[len(b.events)-1]
		if last.Type == ev.Type {
			if lk, _ := coalesceKey(*last); lk == key {
				if merged, ok := mergeField(last.Payload, ev.Payload, field); ok {
					last.Payload = merged
					last.Received = ev.Received
					return
				}
			}
		}
	}
	b.events = append(b.events, ev)
}

func mergeField(a, b json.RawMessage, field string) (json.RawMessage, bool) {
	var ma, mb map[string]any
	if json.Unmarshal(a, &ma) != nil || json.Unmarshal(b, &mb) != nil {
		return nil, false
	}
	alt := "text"
	sa, _ := ma[field].(string)
	sb, _ := mb[field].(string)
	if field == "delta" {
		ta, _ := ma[alt].(string)
		tb, _ := mb[alt].(string)
		if ta != "" || tb != "" {
			ma[alt] = ta + tb
		}
	}
	ma[field] = sa + sb
	out, err := json.Marshal(ma)
	if err != nil {
		return nil, false
	}
	return out, true
}
