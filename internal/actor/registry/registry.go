// Package registry tracks live actor records: identity, lifecycle state
// and supervision statistics. It is safe for concurrent use and enforces
// unique actor identities per engine.
package registry

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/actor/lifecycle"
)

// ErrDuplicate is returned when registering an actor ID that is already
// registered (or still present as a terminated record).
var ErrDuplicate = errors.New("registry: duplicate actor id")

// ErrNotFound is returned for unknown actor IDs.
var ErrNotFound = errors.New("registry: actor not found")

// Record is the registry view of one actor.
type Record struct {
	ID           string
	Kind         string
	State        lifecycle.State
	RestartCount int
	LastError    string
	StartedAt    time.Time
	LastRestart  *time.Time
	StoppedAt    *time.Time
}

// Registry is the concurrency-safe actor record store.
type Registry struct {
	mu      sync.RWMutex
	entries map[string]*Record
}

// New creates an empty registry.
func New() *Registry {
	return &Registry{entries: map[string]*Record{}}
}

// Register adds a new actor record. It fails on duplicate IDs.
func (r *Registry) Register(id, kind string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[id]; ok {
		return fmt.Errorf("%w: %s", ErrDuplicate, id)
	}
	r.entries[id] = &Record{ID: id, Kind: kind, State: lifecycle.Created, StartedAt: time.Now().UTC()}
	return nil
}

// Lookup copies the current record for id.
func (r *Registry) Lookup(id string) (Record, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rec, ok := r.entries[id]
	if !ok {
		return Record{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return *rec, nil
}

// Update mutates a record under the registry lock. The fn receives a copy
// and writes back; returning the zero Record leaves the entry untouched.
func (r *Registry) Update(id string, fn func(Record) Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.entries[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	updated := fn(*rec)
	if (updated == Record{}) {
		return nil
	}
	updated.ID = rec.ID
	*rec = updated
	return nil
}

// SetState is a convenience helper for lifecycle observers.
func (r *Registry) SetState(id string, state lifecycle.State) {
	_ = r.Update(id, func(rec Record) Record {
		rec.State = state
		if state.Terminal() {
			now := time.Now().UTC()
			rec.StoppedAt = &now
		}
		return rec
	})
}

// Remove deletes the record entirely.
func (r *Registry) Remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.entries, id)
}

// List returns all records sorted by ID.
func (r *Registry) List() []Record {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Record, 0, len(r.entries))
	for _, rec := range r.entries {
		out = append(out, *rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Size returns the number of tracked records.
func (r *Registry) Size() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.entries)
}
