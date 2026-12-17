package application

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/events"
)

// Pushed derived state (PERF-WIRE-15): an optional event is delivered
// only on the subscriptions that accepted it (events.subscribe
// {accept}), and the module that pushes it works the value out only
// while someone wants it.

// Wants reports whether a live subscription of the session accepted the
// optional event type.
func (e *EventService) Wants(sessionID, typ string) bool {
	return e.bus != nil && e.bus.Wants(sessionID, typ)
}

// Optional publishes an optional ephemeral event (its type is the accept
// name) to the session's subscriptions that accepted it. payload is
// encoded as is (a struct keeps its field order).
func (e *EventService) Optional(_ context.Context, sessionID, typ string, payload any) {
	if e.bus == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	e.bus.PublishAccepted(sessionID, typ, events.Envelope{
		ID: domain.NewEventID(), Type: typ, Version: 1, SessionID: sessionID,
		OccurredAt: time.Now().UTC(), Payload: raw,
	})
}
