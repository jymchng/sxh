package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/events"
)

// EventRepo appends durable events. AppendTx allocates a strictly
// monotonic per-session sequence, inserts the event row and its outbox
// entry inside the caller's transaction, so the authoritative state
// transition and the event record commit atomically.
//
// Append hooks (OnAppend) are per repository instance: NewRepos creates
// the registry; a zero EventRepo runs no hooks.
type EventRepo struct {
	hooks *appendHooks
}

// AppendHook runs inside the transaction that appends a durable event of
// the type it was registered for, just before the event row is written.
// It may add or change payload fields (the stored and delivered payload
// is the map after every hook ran) and write its own rows through r, in
// the same transaction. Returning an error aborts the whole transaction:
// the caller's state change and every event in it. payload is the event
// payload decoded with json.Decoder.UseNumber (numbers are json.Number).
// Hooks must be fast and must not call out of the process; they may run
// more than once for one event when the transaction is retried.
type AppendHook func(ctx context.Context, r Runner, sessionID string, payload map[string]any) error

type appendHooks struct {
	mu     sync.RWMutex
	byType map[string][]AppendHook
}

func newEventRepo() EventRepo {
	return EventRepo{hooks: &appendHooks{byType: map[string][]AppendHook{}}}
}

// OnAppend registers an append hook for one event type. Hooks of a type
// run in registration order. It panics on a zero EventRepo (one not
// built by NewRepos), where the registration would be silently lost.
func (e EventRepo) OnAppend(eventType string, h AppendHook) {
	if e.hooks == nil {
		panic("sqlite: EventRepo.OnAppend on a repository not built by NewRepos")
	}
	if eventType == "" || h == nil {
		return
	}
	e.hooks.mu.Lock()
	defer e.hooks.mu.Unlock()
	e.hooks.byType[eventType] = append(e.hooks.byType[eventType], h)
}

func (e EventRepo) hooksFor(eventType string) []AppendHook {
	if e.hooks == nil {
		return nil
	}
	e.hooks.mu.RLock()
	defer e.hooks.mu.RUnlock()
	return e.hooks.byType[eventType]
}

// runAppendHooks applies the hooks registered for eventType to payload.
func (e EventRepo) runAppendHooks(ctx context.Context, r Runner, sessionID, eventType string, payload []byte) ([]byte, error) {
	hs := e.hooksFor(eventType)
	if len(hs) == 0 {
		return payload, nil
	}
	m := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("sqlite: append hook for %s: decode payload: %w", eventType, err)
	}
	if m == nil {
		m = map[string]any{}
	}
	for _, h := range hs {
		if err := h(ctx, r, sessionID, m); err != nil {
			return nil, fmt.Errorf("sqlite: append hook for %s: %w", eventType, err)
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("sqlite: append hook for %s: encode payload: %w", eventType, err)
	}
	return out, nil
}

// AppendTx appends events for sessionID inside tx and returns the sealed
// envelopes. Registered append hooks run for each event before its row
// is written.
func (e EventRepo) AppendTx(ctx context.Context, r Runner, sessionID string, evs ...events.NewEvent) ([]events.Envelope, error) {
	if len(evs) == 0 {
		return nil, nil
	}
	out := make([]events.Envelope, 0, len(evs))
	for _, ev := range evs {
		payload := ev.Payload
		if payload == nil {
			payload = []byte("{}")
		}
		payload, err := e.runAppendHooks(ctx, r, sessionID, ev.Type, payload)
		if err != nil {
			return nil, err
		}
		seq, err := nextSequence(ctx, r, "evt:"+sessionID)
		if err != nil {
			return nil, err
		}
		id := domain.NewEventID()
		occurred := now()
		if _, err := r.ExecContext(ctx, `INSERT INTO events
			(id, session_id, type, version, sequence, occurred_at, correlation, causation, payload)
			VALUES(?,?,?,?,?,?,?,?,?)`,
			id, sessionID, ev.Type, ev.Version, seq, nano(occurred), ev.Correlation, ev.Causation, string(payload)); err != nil {
			return nil, fmt.Errorf("sqlite: insert event %s: %w", ev.Type, err)
		}
		markEvent(r, sessionID, ev.Type, seq)
		if _, err := r.ExecContext(ctx, `INSERT INTO outbox
			(id, session_id, event_id, status, attempts, next_attempt_at, created_at)
			VALUES(?,?,?,?,?,?,?)`,
			domain.NewID("obx"), sessionID, id, "pending", 0, nano(occurred), nano(occurred)); err != nil {
			return nil, fmt.Errorf("sqlite: enqueue outbox for %s: %w", id, err)
		}
		out = append(out, events.Envelope{
			ID:          id,
			Type:        ev.Type,
			Version:     ev.Version,
			SessionID:   sessionID,
			Sequence:    seq,
			OccurredAt:  occurred,
			Correlation: ev.Correlation,
			Causation:   ev.Causation,
			Payload:     payload,
		})
	}
	return out, nil
}

// EventStore is the read side of the durable log; it implements
// events/store.Store for replay and replay-to-live handoff.
type EventStore struct {
	db *DB
}

// NewEventStore returns the durable log reader.
func NewEventStore(db *DB) *EventStore { return &EventStore{db: db} }

// Replay returns events of sessionID with sequence > afterSeq, ordered by
// sequence, optionally filtered by type; limit <= 0 means unlimited.
func (s *EventStore) Replay(ctx context.Context, sessionID string, afterSeq int64, limit int, types []string) ([]events.Envelope, error) {
	q := `SELECT id, session_id, type, version, sequence, occurred_at, correlation, causation, payload
		FROM events WHERE session_id=? AND sequence>?`
	args := []any{sessionID, afterSeq}
	if len(types) > 0 {
		q += ` AND type IN (` + strings.Repeat("?,", len(types)-1) + `?)`
		for _, t := range types {
			args = append(args, t)
		}
	}
	q += ` ORDER BY sequence`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.inner.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: replay %s: %w", sessionID, err)
	}
	defer rows.Close()
	var out []events.Envelope
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// Latest returns the session's current durable high-water mark.
func (s *EventStore) Latest(ctx context.Context, sessionID string) (int64, bool, error) {
	var last sql.NullInt64
	err := s.db.inner.QueryRowContext(ctx,
		`SELECT MAX(sequence) FROM events WHERE session_id=?`, sessionID).Scan(&last)
	if err != nil {
		return 0, false, fmt.Errorf("sqlite: latest %s: %w", sessionID, err)
	}
	if !last.Valid {
		return 0, false, nil
	}
	return last.Int64, true, nil
}

// GetTx loads one event by ID.
func (s *EventStore) GetTx(ctx context.Context, r Runner, id string) (events.Envelope, error) {
	row := r.QueryRowContext(ctx, `SELECT id, session_id, type, version, sequence, occurred_at, correlation, causation, payload
		FROM events WHERE id=?`, id)
	return scanEvent(row)
}

func scanEvent(rs rowScanner) (events.Envelope, error) {
	var (
		ev       events.Envelope
		occurred int64
		payload  string
	)
	err := rs.Scan(&ev.ID, &ev.SessionID, &ev.Type, &ev.Version, &ev.Sequence, &occurred, &ev.Correlation, &ev.Causation, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return ev, ErrNotFound
	}
	if err != nil {
		return ev, fmt.Errorf("sqlite: scan event: %w", err)
	}
	ev.OccurredAt = fromNano(occurred)
	ev.Payload = []byte(payload)
	return ev, nil
}
