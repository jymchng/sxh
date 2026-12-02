// Package message defines the actor messaging primitives: the Message
// interface, request/response correlation and metadata envelopes.
//
// Delivery semantics (normative): in-memory delivery is at-most-once and
// FIFO per actor mailbox. Exactly-once effects require durable commands,
// idempotency keys and transactional state transitions at the application
// layer; the runtime never claims exactly-once delivery.
package message

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

// Message is the unit of communication between actors.
type Message interface {
	Type() string
}

// Response is the correlated outcome of a Request.
type Response struct {
	Value any
	Err   error
}

// OK wraps a successful response value.
func OK(v any) Response { return Response{Value: v} }

// Error wraps a failed response.
func Error(err error) Response { return Response{Err: err} }

// ErrNotHandled is returned to a caller whose request was processed by an
// actor handler without an explicit response. The behaviour is deliberate
// and deterministic: silence is surfaced, never left hanging.
var ErrNotHandled = errors.New("message: request not handled")

// ErrActorStopped is returned to pending requests when the target actor
// terminates before responding.
var ErrActorStopped = errors.New("message: actor stopped before responding")

// Request correlates a payload with a single-shot reply channel. The reply
// channel is buffered with capacity 1 so responders never block, and late
// responses after caller timeout are simply discarded.
type Request struct {
	ID        string
	CreatedAt time.Time
	Payload   Message

	reply chan Response
}

// NewRequest creates a correlated request with a fresh identifier.
func NewRequest(payload Message) *Request {
	return &Request{
		ID:        NewID(),
		CreatedAt: time.Now().UTC(),
		Payload:   payload,
		reply:     make(chan Response, 1),
	}
}

// Respond delivers the response at most once. It returns false when a
// response was already sent (double-reply) or the caller abandoned the
// request (late response). Safe for concurrent use.
func (r *Request) Respond(resp Response) bool {
	if r == nil {
		return false
	}
	select {
	case r.reply <- resp:
		return true
	default:
		return false
	}
}

// Wait exposes the receive side of the reply channel.
func (r *Request) Wait() <-chan Response { return r.reply }

// Type implements Message so requests travel through mailboxes.
func (r *Request) Type() string {
	if r != nil && r.Payload != nil {
		return "request:" + r.Payload.Type()
	}
	return "request"
}

// Envelope attaches correlation metadata to a message without changing its
// payload type. Causation points at the message that triggered this one;
// correlation points at the originating user-level operation.
type Envelope struct {
	ID            string
	CorrelationID string
	CausationID   string
	Timestamp     time.Time
	Payload       Message
}

// Wrap builds an envelope around a payload.
func Wrap(payload Message, correlation, causation string) *Envelope {
	return &Envelope{
		ID:            NewID(),
		CorrelationID: correlation,
		CausationID:   causation,
		Timestamp:     time.Now().UTC(),
		Payload:       payload,
	}
}

// NewID returns a random 24-character hex identifier. It is used for
// message correlation and never as a durable primary key.
func NewID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing is unrecoverable for correlation purposes.
		panic("message: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}
