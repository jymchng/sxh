package server

// events.subscribe_all: the global lifecycle feed (BE-E2, hub data). One
// subscription receives the lifecycle events of every session, so a hub
// updates without one subscription per session. Contract:
// docs/protocol/agents.md §3.6.
//
// It rides the bus's cross-session tap (subscription.Bus.SubscribeAll):
// events of one session arrive in sequence order (the outbox dispatcher
// publishes them in order); no order is defined across sessions. The feed
// is live only. When the tap overflows for a slow client the
// subscription ends with events.closed (reason "overflow"), so loss is
// never silent; the client reads session.overview and subscribes again.

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

func init() {
	RegisterRoutes("events_global", globalEventRoutes)
	RegisterFeatures("global_events")
}

// DefaultGlobalKinds is the event selection of events.subscribe_all
// without kinds.
var DefaultGlobalKinds = []string{
	event.SessionCreated, event.SessionUpdated, event.SessionArchived, event.SessionPaused, event.SessionResumed,
	event.SessionCompleted, event.SessionFailed, event.SessionStalled, event.SessionUnstalled, event.SessionJobState,
	event.TurnStarted, event.TurnStatusChanged, event.TurnQueued, event.TurnCompleted, event.TurnFailed,
	event.TurnCancelled, event.TurnInterrupted,
	event.PermissionRequested, event.PermissionApproved, event.PermissionDenied, event.PermissionExpired,
	event.PermissionCancelled,
	"interaction.*", "subagent.*", event.MessageReceived, event.MessageDelivered,
}

// globalExcluded never rides the global feed: conversation content.
var globalExcluded = map[string]bool{event.MessageCreated: true, event.MessageUpdated: true}

// Global feed buffer bounds.
const (
	defaultGlobalBuffer = 1024
	maxGlobalBuffer     = 65536
)

// kindFilter matches event types against exact names and "prefix.*"
// patterns.
type kindFilter struct {
	exact    map[string]bool
	prefixes []string
}

func (f kindFilter) match(typ string) bool {
	if globalExcluded[typ] {
		return false
	}
	if f.exact[typ] {
		return true
	}
	for _, p := range f.prefixes {
		if strings.HasPrefix(typ, p) {
			return true
		}
	}
	return false
}

// parseKinds validates a kinds selection: exact durable type names or
// prefixes ending in ".*". It returns the filter and the normalised list.
func parseKinds(kinds []string) (kindFilter, []string, *jsonrpc.Error) {
	if len(kinds) == 0 {
		kinds = DefaultGlobalKinds
	}
	f := kindFilter{exact: map[string]bool{}}
	seen := map[string]bool{}
	var out []string
	for _, k := range kinds {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		switch {
		case strings.HasSuffix(k, ".*"):
			p := strings.TrimSuffix(k, "*")
			if p == "." || strings.Contains(strings.TrimSuffix(p, "."), "*") {
				return f, nil, jsonrpc.InvalidParams("invalid kind pattern " + k)
			}
			f.prefixes = append(f.prefixes, p)
		case strings.Contains(k, "*"):
			return f, nil, jsonrpc.InvalidParams("invalid kind pattern " + k + " (use a prefix such as subagent.*)")
		case event.IsEphemeral(k):
			return f, nil, jsonrpc.InvalidParams(k + " is an ephemeral event; the global feed carries durable lifecycle events only")
		case globalExcluded[k]:
			return f, nil, jsonrpc.InvalidParams(k + " is conversation content and is not available on the global feed")
		default:
			f.exact[k] = true
		}
		out = append(out, k)
	}
	if len(out) == 0 {
		return f, nil, jsonrpc.InvalidParams("kinds selects nothing")
	}
	sort.Strings(out)
	return f, out, nil
}

// noStream fills subPump.stream for a pump without a durable replay
// stream.
type noStream struct{}

func (noStream) Next(ctx context.Context) (events.Envelope, error) {
	<-ctx.Done()
	return events.Envelope{}, ctx.Err()
}
func (noStream) Cursor() int64 { return 0 }
func (noStream) Close()        {}

// subscribeAll registers a global feed pump for a streaming connection.
func (s *Server) subscribeAll(ci *ConnInfo, f kindFilter, buffer int) uint64 {
	if buffer <= 0 {
		buffer = defaultGlobalBuffer
	}
	if buffer > maxGlobalBuffer {
		buffer = maxGlobalBuffer
	}
	tap := s.app.Bus().SubscribeAll(subscription.Durable, buffer)
	subID := s.nextSubID.Add(1)
	pctx, cancel := context.WithCancel(ci.Ctx())
	pump := &subPump{id: subID, cancel: cancel, stream: noStream{}, eph: tap}
	ci.mu.Lock()
	ci.subs[subID] = pump
	ci.mu.Unlock()

	go func() {
		defer func() {
			ci.mu.Lock()
			delete(ci.subs, subID)
			ci.mu.Unlock()
			pump.stop()
		}()
		for {
			env, ok := tap.Next(pctx)
			if !ok {
				return
			}
			if n := tap.Dropped(); n > 0 {
				if pctx.Err() == nil {
					raw, err := jsonrpc.NewNotification(methods.NotifyEventsClosed, map[string]any{
						"subscription_id": subID, "global": true, "dropped": n,
						"reason": "overflow: the global feed lost events; read session.overview and subscribe again",
					})
					if err == nil {
						ci.Send(raw, kindResponse)
					}
				}
				return
			}
			if !f.match(env.Type) {
				continue
			}
			raw, err := jsonrpc.NewNotification(methods.NotifyEvent, dto.EventFrame{
				SubscriptionID: subID, SessionID: env.SessionID, Kind: string(events.KindDurable), Envelope: env,
			})
			if err != nil {
				continue
			}
			if !ci.Send(raw, events.KindDurable) {
				return
			}
		}
	}()
	return subID
}

func globalEventRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.EventsSubscribeAll, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Kinds  []string `json:"kinds"`
				Buffer int      `json:"buffer"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			f, kinds, rerr := parseKinds(p.Kinds)
			if rerr != nil {
				return nil, rerr
			}
			ci := connFrom(ctx)
			if ci == nil {
				return nil, jsonrpc.InvalidParams("events.subscribe_all requires a streaming transport (Unix socket or WebSocket)")
			}
			id := s.subscribeAll(ci, f, p.Buffer)
			return map[string]any{"subscription_id": id, "kinds": kinds}, nil
		}},
		{Method: methods.EventsUnsubscribeAll, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SubscriptionID uint64 `json:"subscription_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			ci := connFrom(ctx)
			if ci == nil {
				return nil, jsonrpc.InvalidParams("subscriptions require a streaming transport")
			}
			if !ci.unsubscribe(p.SubscriptionID) {
				return nil, jsonrpc.NotFound("unknown subscription")
			}
			return map[string]any{"unsubscribed": true}, nil
		}},
	}
}
