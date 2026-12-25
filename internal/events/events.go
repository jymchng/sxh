package events

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
)

// Kind distinguishes durable domain events from ephemeral signals.
type Kind string

// KindDurable marks durable domain events (persisted, sequenced, replayable);
// KindEphemeral marks live-only progress signals (never persisted, sequence 0).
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

	// The record the event announces, attached by the daemon when it
	// delivers the event (feature event_records_inline, PERF-WIRE-11):
	// the conversation item of message.created / message.updated, the
	// turn of turn.*, the approval of permission.requested, each in the
	// form conversation.get, turn.get and permission.get answer. Never
	// stored (the stored event keeps its ids); absent from older
	// daemons' events, so a client keeps its fetch as the fallback.
	InlineItem     json.RawMessage `json:"item,omitempty"`
	InlineTurn     json.RawMessage `json:"turn,omitempty"`
	InlineApproval json.RawMessage `json:"approval,omitempty"`
	// Record is the record as the committing code held it in memory
	// (a conversation.Item value for message.created), which the
	// daemon encodes into the Inline fields instead of reading it back.
	// Never encoded.
	Record any `json:"-"`
	// FromOutbox marks an envelope the dispatcher read from the outbox
	// (recovery, or a read that came between a commit and its hand-off):
	// it has no Record although its commit may hand one over. Never
	// encoded.
	FromOutbox bool `json:"-"`
	// Wire caches the event's encoding for every connection that
	// delivers it (set by the bus; PERF-WIRE-14). Never encoded; an
	// envelope changed after publication drops it.
	Wire *Wire `json:"-"`
}

// HasInline reports whether the envelope carries an inline record.
func (e Envelope) HasInline() bool {
	return len(e.InlineItem) > 0 || len(e.InlineTurn) > 0 || len(e.InlineApproval) > 0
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
