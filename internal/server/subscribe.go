package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/events"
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

// replayPage fetches a bounded durable replay batch and the cursor to
// continue from.
func (s *Server) replayPage(ctx context.Context, sessionID string, after int64, limit int, types ...string) ([]dto.EventFrame, int64, *jsonrpc.Error) {
	if limit <= 0 {
		limit = 256
	}
	envs, err := s.app.EventsReplay(ctx, sessionID, after, limit, types)
	if err != nil {
		return nil, 0, appErr(err)
	}
	out := make([]dto.EventFrame, 0, len(envs))
	var latest int64 = after
	for _, env := range envs {
		out = append(out, dto.EventFrame{
			SubscriptionID: 0,
			SessionID:      sessionID,
			Kind:           string(env.Kind()),
			Envelope:       env,
		})
		if env.Sequence > latest {
			latest = env.Sequence
		}
	}
	if seq, exists, err := s.app.EventsLatest(ctx, sessionID); err == nil && !exists {
		latest = after
	} else if err == nil && seq > latest {
		latest = after // limit cut the page short; cursor = last returned
	}
	return out, latest, nil
}

// subscribe registers a live replay-to-live pump for a streaming
// connection. It returns the subscription id and the cursor the pump
// starts from (the client's cursor).
func (s *Server) subscribe(ctx context.Context, ci *ConnInfo, sessionID string, after int64, buffer int) (uint64, int64, error) {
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
	pump := &subPump{id: subID, cancel: cancel, stream: stream, eph: ephSub}
	ci.mu.Lock()
	ci.subs[subID] = pump
	ci.mu.Unlock()

	forward := func(env events.Envelope) bool {
		frame := dto.EventFrame{
			SubscriptionID: subID,
			SessionID:      sessionID,
			Kind:           string(env.Kind()),
			Envelope:       env,
		}
		raw, err := jsonrpc.NewNotification(methods.NotifyEvent, frame)
		if err != nil {
			return false
		}
		ok := ci.Send(raw, env.Kind())
		if !ok && env.Kind() == events.KindDurable {
			// Durable overflow: close the connection; the client
			// reconnects and replays from its cursor. No silent loss.
			ci.closeConn()
			return false
		}
		return true // ephemeral drops are counted and acceptable
	}

	// Durable pump: replay-to-live stream.
	go func() {
		defer func() {
			ci.mu.Lock()
			delete(ci.subs, subID)
			ci.mu.Unlock()
			stream.Close()
			ephSub.Unsubscribe()
			cancel()
		}()
		for {
			env, err := stream.Next(pctx)
			if err != nil {
				return // cancelled or closed; gaps detectable via sequences
			}
			if !forward(env) {
				return
			}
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

func (ci *ConnInfo) unsubscribe(subID uint64) bool {
	ci.mu.Lock()
	defer ci.mu.Unlock()
	p, ok := ci.subs[subID]
	if !ok {
		return false
	}
	delete(ci.subs, subID)
	p.cancel()
	p.stream.Close()
	return true
}

var _ = json.Marshal
