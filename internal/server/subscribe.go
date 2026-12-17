package server

import (
	"context"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/replay"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// ctxKey carries the ConnInfo through request contexts.
type ctxKey struct{}

func withConn(ctx context.Context, ci *ConnInfo) context.Context {
	return context.WithValue(ctx, ctxKey{}, ci)
}

func connFrom(ctx context.Context) *ConnInfo {
	ci, _ := ctx.Value(ctxKey{}).(*ConnInfo)
	return ci
}

// backfillPage bounds one store read while closing a live gap.
const backfillPage = 512

// replayPage fetches a bounded durable replay batch and the cursor to
// continue from. B10: the cursor is the sequence of the last returned
// event (or after, when the page is empty), so a client paging with it
// neither skips nor re-reads events.
func (s *Server) replayPage(ctx context.Context, sessionID string, after int64, limit int, types ...string) ([]dto.EventFrame, int64, *jsonrpc.Error) {
	if limit <= 0 {
		limit = 256
	}
	envs, err := s.app.EventsReplay(ctx, sessionID, after, limit, types)
	if err != nil {
		return nil, 0, appErr(err)
	}
	out := make([]dto.EventFrame, 0, len(envs))
	cursor := after
	for _, env := range envs {
		out = append(out, dto.EventFrame{
			SubscriptionID: 0,
			SessionID:      sessionID,
			Kind:           string(env.Kind()),
			Envelope:       env,
		})
		if env.Sequence > cursor {
			cursor = env.Sequence
		}
	}
	return out, cursor, nil
}

// subscribe registers a live replay-to-live pump for a streaming
// connection. It returns the subscription id and the cursor the pump
// starts from (the client's cursor).
//
// Delivery contract (B13): durable events reach the client contiguously
// and in order. When the live feed loses events (a slow subscriber
// overflowed the bus), the pump backfills the missing range from the
// event store. If it cannot, it sends an events.gap notification and
// ends the subscription; any other abnormal end sends events.closed. A
// subscription never stops silently. Durable frames apply backpressure
// to the pump (see outbound); a connection that stays stalled is closed.
//
// accept is the client's events.subscribe {accept} list: the optional
// events it names (OptionalEvents) are delivered on this subscription.
func (s *Server) subscribe(ctx context.Context, ci *ConnInfo, sessionID string, after int64, buffer int, accept ...string) (uint64, int64, error) {
	stream, err := s.app.EventsSubscribe(ctx, sessionID, after, buffer)
	if err != nil {
		return 0, 0, err
	}
	subID := s.nextSubID.Add(1)
	// The pump runs on the CONNECTION context, not the request context:
	// it must outlive the events.subscribe RPC that created it.
	pctx, cancel := context.WithCancel(ci.Ctx())
	// Ephemeral progress signals ride a separate live subscription; the
	// durable stream remains the replayable, ordered authority (the two
	// channels may interleave; they are distinguishable by kind).
	ephSub := s.app.Bus().Subscribe(sessionID, subscription.Ephemeral, buffer)
	ephSub.Accept(optionalEvents(accept)...)
	pump := &subPump{id: subID, cancel: cancel, stream: stream, eph: ephSub}
	ci.mu.Lock()
	ci.subs[subID] = pump
	ci.mu.Unlock()

	var compact compactState // the ephemeral pump's only
	forward := func(env events.Envelope) bool {
		// Live events carry their record from the dispatcher; replayed
		// and backfilled ones come from the store without it.
		if !env.HasInline() {
			if rec := s.withRecord(pctx, env); rec.HasInline() {
				env = rec
				env.Wire = nil // changed: its cached encoding is not this
			}
		}
		kind := env.Kind()
		if kind == events.KindEphemeral {
			// Text deltas merge in the queue (PERF-WIRE-13) and go
			// compact to a client that asked (PERF-WIRE-14).
			if d, ok := env.DeltaOf(); ok {
				m := &frameMerge{sub: subID, session: sessionID, compact: ci.compact.Load() && compact.use(d)}
				var raw []byte
				if m.compact {
					raw = compactFrame(subID, d)
				} else {
					var err error
					if raw, err = eventFrame(subID, sessionID, string(kind), env); err != nil {
						return true
					}
				}
				m.run = events.NewDeltaRun(env, d)
				return ci.out.pushDelta(raw, m, d) || true
			}
		}
		raw, err := eventFrame(subID, sessionID, string(kind), env)
		if err != nil {
			return false
		}
		// Durable: blocks under backpressure; on a stalled or closed
		// connection Send closes it (the client reconnects and replays).
		// Ephemeral: dropped under pressure, never fatal.
		return ci.Send(raw, kind) || kind == events.KindEphemeral
	}
	notify := func(method string, payload map[string]any) {
		raw, err := jsonrpc.NewNotification(method, payload)
		if err == nil {
			ci.Send(raw, kindResponse)
		}
	}

	// Durable pump: replay-to-live stream with gap backfill.
	go func() {
		defer func() {
			ci.mu.Lock()
			delete(ci.subs, subID)
			ci.mu.Unlock()
			pump.stop()
		}()
		last := after
		for {
			env, err := stream.Next(pctx)
			if err != nil {
				if pctx.Err() != nil {
					return // unsubscribed or connection closed: normal end
				}
				gap, isGap := replay.IsGap(err)
				if !isGap {
					notify(methods.NotifyEventsClosed, map[string]any{
						"subscription_id": subID, "session_id": sessionID,
						"reason": err.Error(), "cursor": last,
					})
					return
				}
				if !s.backfill(pctx, sessionID, last, gap.Got, forward, &last) {
					if pctx.Err() == nil {
						notify(methods.NotifyEventsGap, map[string]any{
							"subscription_id": subID, "session_id": sessionID,
							"expected": last + 1, "got": gap.Got, "cursor": last,
						})
					}
					return
				}
				// fall through: deliver the observed event itself
			}
			if env.Sequence <= last {
				continue // already delivered by a backfill
			}
			if !forward(env) {
				return
			}
			last = env.Sequence
		}
	}()
	// Ephemeral pump: live progress signals only.
	go func() {
		for {
			env, ok := ephSub.Next(pctx)
			if !ok {
				return
			}
			if !forward(env) {
				return
			}
		}
	}()
	return subID, after, nil
}

// backfill forwards the stored durable events in (last, got) and
// reports whether the range was delivered contiguously. *last tracks the
// last forwarded sequence.
func (s *Server) backfill(ctx context.Context, sessionID string, from, got int64, forward func(events.Envelope) bool, last *int64) bool {
	*last = from
	for *last+1 < got {
		want := got - 1 - *last
		if want > backfillPage {
			want = backfillPage
		}
		envs, err := s.app.EventsReplay(ctx, sessionID, *last, int(want), nil)
		if err != nil || len(envs) == 0 {
			return false
		}
		for _, env := range envs {
			if env.Sequence >= got {
				return true
			}
			if env.Sequence != *last+1 {
				return false // the store itself has a hole: report it
			}
			if !forward(env) {
				return false
			}
			*last = env.Sequence
		}
	}
	return true
}

func (ci *ConnInfo) unsubscribe(subID uint64) bool {
	ci.mu.Lock()
	p, ok := ci.subs[subID]
	if ok {
		delete(ci.subs, subID)
	}
	ci.mu.Unlock()
	if !ok {
		return false
	}
	p.stop()
	return true
}
