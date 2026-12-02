// Package events provides the sxh event-system building blocks: the event
// envelope, the durable store contract, the ephemeral subscription bus,
// the transactional outbox contract, the outbox dispatcher and the
// race-free replay-to-live stream.
//
// Normative rules implemented here:
//   - durable domain events are the authoritative record of state
//     transitions; ephemeral events are live progress signals only;
//   - per-session durable event sequences are strictly monotonic;
//   - ephemeral events may be dropped under pressure and never block
//     publishers;
//   - replay-to-live handoff registers the live subscription before the
//     high-water mark is captured, so no committed event is lost; the
//     client detects any gap from sequence numbers and can replay.
package events

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
)

// Kind distinguishes durable domain events from ephemeral signals.
type Kind string

const (
	KindDurable   Kind = "durable"
	KindEphemeral Kind = "ephemeral"
)

// Envelope is the wire and storage representation of one event. Payloads
// are versioned JSON documents, never serialised internal domain objects.
type Envelope struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Version     int             `json:"version"`
	SessionID   string          `json:"session_id"`
	Sequence    int64           `json:"sequence"`
	OccurredAt  time.Time       `json:"occurred_at"`
	Correlation string          `json:"correlation,omitempty"`
	Causation   string          `json:"causation,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

// Kind classifies the envelope from its type name.
func (e Envelope) Kind() Kind {
	if event.IsEphemeral(e.Type) {
		return KindEphemeral
	}
	return KindDurable
}

// NewEvent is an event prior to persistence (no ID, sequence or timestamp).
type NewEvent struct {
	Type        string
	Version     int
	Correlation string
	Causation   string
	Payload     json.RawMessage
}

// Publisher is the application-facing event publication API. Durable
// publication commits the state transition and the event atomically; the
// implementation lives with the storage layer and wakes the outbox
// dispatcher after commit.
type Publisher interface {
	PublishDurable(ctx context.Context, sessionID string, ev NewEvent) (Envelope, error)
	PublishEphemeral(ctx context.Context, sessionID string, ev NewEvent)
}
