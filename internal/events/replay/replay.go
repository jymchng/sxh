// Package replay implements the race-free replay-to-live handoff.
//
// Required sequence (normative, from the PRD):
//  1. register the live subscription;
//  2. capture the durable event high-water mark;
//  3. replay events after the client's requested cursor up to the
//     high-water mark;
//  4. deliver live durable events beyond the high-water mark.
//
// Because the live subscription is registered BEFORE the high-water mark
// is read, every durable event committed after the read is already flowing
// into the subscription buffer, and every event committed before the read
// is included in the replay set. Duplicates across the two phases are
// eliminated by tracking the last emitted sequence; the subscriber never
// misses an event and never receives one twice without detection. If the
// subscriber buffer overflows while the client is still replaying, the gap
// is detectable: Next returns ErrGap with the expected and observed
// sequences so the client can reconnect with a fresh cursor.
package replay

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/store"
	"github.com/sxh-io/sxh/internal/events/subscription"
)

// ErrGap reports a detectable discontinuity in the durable sequence.
type ErrGap struct {
	Expected int64 // first sequence the client should have received
	Got      int64 // sequence actually observed
}

func (e ErrGap) Error() string {
	return fmt.Sprintf("replay: sequence gap: expected %d, got %d", e.Expected, e.Got)
}

// Stream is a durable-event stream starting at a client cursor and
// transparently handing over from replay to live delivery.
type Stream struct {
	sub       *subscription.Subscription
	sessionID string
	lastSeq   int64 // last sequence emitted to the caller
	replay    []events.Envelope
	rp        int
	hw        int64 // captured high-water mark
	closed    bool
	// st is read again whenever the live subscription dropped events.
	st        store.Store
	seenDrops int64
	catchUps  int
}

// NewLiveStream subscribes to sessionID and replays events after afterSeq.
// buffer is the live subscription buffer capacity (<=0 selects the bus
// default).
func NewLiveStream(ctx context.Context, st store.Store, bus *subscription.Bus, sessionID string, afterSeq int64, buffer int) (*Stream, error) {
	// (1) Register the live subscription first: nothing committed from now
	// on can be missed.
	sub := bus.Subscribe(sessionID, subscription.Durable, buffer)
	// (2) Capture the high-water mark.
	hw, _, err := st.Latest(ctx, sessionID)
	if err != nil {
		sub.Unsubscribe()
		return nil, fmt.Errorf("replay: latest for %s: %w", sessionID, err)
	}
	// (3) Replay everything after the cursor (trimmed to the mark; events
	// beyond the mark arrive live through the subscription).
	replay, err := st.Replay(ctx, sessionID, afterSeq, 0, nil)
	if err != nil {
		sub.Unsubscribe()
		return nil, fmt.Errorf("replay: fetch for %s: %w", sessionID, err)
	}
	trimmed := replay[:0]
	for _, ev := range replay {
		if ev.Sequence <= hw {
			trimmed = append(trimmed, ev)
		}
	}
	return &Stream{
		sub:       sub,
		sessionID: sessionID,
		lastSeq:   afterSeq,
		replay:    trimmed,
		hw:        hw,
		st:        st,
	}, nil
}

// Next returns the next durable event in session order. It returns
// (Envelope{}, ctx.Err()) on cancellation and (Envelope{}, ErrGap) when a
// discontinuity is detected; after a gap the stream continues from the
// observed sequence so callers may keep streaming after replaying the gap.
//
// Self-healing: the bus drops events for a lagging subscriber (counted
// per subscription). Whenever the drop counter moved, Next first catches
// up from the store, so lost events — including a lost tail, which no
// later live event would ever reveal — are delivered in order instead of
// surfacing as a gap (or as a stream that silently waits forever).
// ErrGap remains for the case where the store cannot be read.
func (s *Stream) Next(ctx context.Context) (events.Envelope, error) {
	for {
		if s.rp < len(s.replay) {
			ev := s.replay[s.rp]
			s.rp++
			if ev.Sequence <= s.lastSeq {
				continue // duplicate across the handoff window
			}
			s.lastSeq = ev.Sequence
			return ev, nil
		}
		if s.st != nil {
			if d := s.sub.Dropped(); d != s.seenDrops {
				missed, err := s.st.Replay(ctx, s.sessionID, s.lastSeq, catchUpPage, nil)
				if err == nil {
					s.seenDrops = d
					s.catchUps++
					if len(missed) == catchUpPage {
						// More may be missing: keep the counter unseen so
						// the next call fetches the following page.
						s.seenDrops = d - 1
					}
					s.replay, s.rp = missed, 0
					if len(missed) > 0 {
						continue
					}
				} else if ctx.Err() != nil {
					return events.Envelope{}, ctx.Err()
				}
			}
		}
		ev, ok := s.sub.Next(ctx)
		if !ok {
			if err := ctx.Err(); err != nil {
				return events.Envelope{}, err
			}
			return events.Envelope{}, fmt.Errorf("replay: stream to %s closed", s.sessionID)
		}
		if ev.Sequence <= s.lastSeq {
			continue // already delivered by the replay phase
		}
		if ev.Sequence > s.lastSeq+1 {
			gap := ErrGap{Expected: s.lastSeq + 1, Got: ev.Sequence}
			s.lastSeq = ev.Sequence
			return ev, gap
		}
		s.lastSeq = ev.Sequence
		return ev, nil
	}
}

// catchUpPage bounds one store read while catching up after drops.
const catchUpPage = 512

// CatchUps reports how many times the stream re-read the store after the
// live subscription dropped events.
func (s *Stream) CatchUps() int { return s.catchUps }

// Cursor returns the sequence of the last delivered event; reconnecting
// clients use it as their replay cursor.
func (s *Stream) Cursor() int64 { return s.lastSeq }

// ExpectedNext returns the sequence the next event must carry.
func (s *Stream) ExpectedNext() int64 { return s.lastSeq + 1 }

// HighWaterMark returns the sequence captured at subscription time.
func (s *Stream) HighWaterMark() int64 { return s.hw }

// Close releases the live subscription.
func (s *Stream) Close() {
	if s == nil || s.closed {
		return
	}
	s.closed = true
	s.sub.Unsubscribe()
}

// IsGap reports whether err is a replay.ErrGap.
func IsGap(err error) (ErrGap, bool) {
	if g, ok := err.(ErrGap); ok {
		return g, true
	}
	return ErrGap{}, false
}
