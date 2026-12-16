package state

import (
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/events"
)

// Event is one envelope plus the records daemonlink fetched for it so the
// reducer stays pure: message.created carries the Item (the daemon's
// payload has no content), turn.started / turn.queued may carry the Turn.
type Event struct {
	events.Envelope
	Item     *Item     // message.created / message.updated content
	Turn     *Turn     // turn record (input, timestamps)
	Approval *Approval // full approval record, when fetched
	Received time.Time // local receive time (clock-skew and stall detection)
}

// Decode unmarshals the payload into v.
func (e Event) Decode(v any) error {
	if len(e.Payload) == 0 {
		return nil
	}
	return json.Unmarshal(e.Payload, v)
}

// At returns the event's server timestamp, falling back to the receive time.
func (e Event) At() time.Time {
	if !e.OccurredAt.IsZero() {
		return e.OccurredAt
	}
	return e.Received
}

// Change reports what an Apply touched, so the app can invalidate caches,
// count new messages for the scroll pill and react to approvals.
//
// The typed events (PERF-TUI-11) tell a structural change from a change
// in place: Appended items were added, Changed items kept their place
// and got a new revision (live output, a result linked to its call, an
// approval), TurnsEnded turns reached a terminal status, Reset replaced
// the whole mirror (Load) and Restructured took items out or moved them
// (a rewind). They come from the session's journal (journal.go), so they
// name every item a reducer touched, also those Items does not list.
// Readers that must see every change whatever path made it (the
// transcript) read the journal itself.
type Change struct {
	Items    []string // item ids added or changed
	NewItems int      // durable items added (for "N new messages")

	Appended     []string     // items added, in order
	Changed      []ItemChange // items changed in place, newest revision
	TurnsEnded   []string     // turns that reached a terminal status
	Restructured bool         // items taken out or moved: rebuild derived lists

	Turns     bool
	Approvals bool
	Workers   bool
	Session   bool
	Stream    bool
	Usage     bool
	Conn      bool
	Reset     bool // whole mirror replaced (Load)
	// Prepended: older items were put in front (older.go): what reads
	// the first items of the session (the first prompt, the first
	// file-change view) may read others now.
	Prepended bool
	Duplicate bool // event at or below the cursor: ignored
	Gap       *Gap // sequence jump: event buffered until the gap is filled
	Unhandled bool // no reducer registered for the type
}

// Gap describes missing durable sequences (After+1 .. Got-1).
type Gap struct {
	After int64 // last contiguous sequence applied
	Got   int64 // first sequence seen past the gap
}

// Merge combines two changes.
func (c Change) Merge(o Change) Change {
	c.Items = append(c.Items, o.Items...)
	c.NewItems += o.NewItems
	c.Appended = append(c.Appended, o.Appended...)
	for _, x := range o.Changed {
		c.Changed = changedOnce(c.Changed, x)
	}
	for _, t := range o.TurnsEnded {
		c.TurnsEnded = appendOnce(c.TurnsEnded, t)
	}
	c.Restructured = c.Restructured || o.Restructured
	c.Prepended = c.Prepended || o.Prepended
	c.Turns = c.Turns || o.Turns
	c.Approvals = c.Approvals || o.Approvals
	c.Workers = c.Workers || o.Workers
	c.Session = c.Session || o.Session
	c.Stream = c.Stream || o.Stream
	c.Usage = c.Usage || o.Usage
	c.Conn = c.Conn || o.Conn
	c.Reset = c.Reset || o.Reset
	c.Duplicate = c.Duplicate && o.Duplicate
	if o.Gap != nil {
		c.Gap = o.Gap
	}
	c.Unhandled = c.Unhandled || o.Unhandled
	return c
}

// Any reports whether anything visible changed.
func (c Change) Any() bool {
	return len(c.Items) > 0 || c.Turns || c.Approvals || c.Workers || c.Session || c.Stream || c.Usage || c.Conn || c.Reset
}

// Reducer applies one event type to the mirror.
type Reducer func(s *Session, e Event) Change

// LoadHook runs after Load so extensions can seed their Ext data from a
// snapshot.
type LoadHook func(s *Session, snap Snapshot)

var (
	regMu     sync.RWMutex
	reducers  = map[string][]Reducer{}
	loadHooks []LoadHook
)

// Register adds a reducer for an event type. Several reducers may handle
// the same type; they run in registration order. Call from init().
func Register(eventType string, fn Reducer) {
	regMu.Lock()
	defer regMu.Unlock()
	reducers[eventType] = append(reducers[eventType], fn)
}

// RegisterLoadHook adds a hook that runs after every Load. Call from init().
func RegisterLoadHook(fn LoadHook) {
	regMu.Lock()
	defer regMu.Unlock()
	loadHooks = append(loadHooks, fn)
}

// HandledEventTypes lists every event type with a registered reducer
// (contract test: every daemon event type is handled or explicitly ignored).
func HandledEventTypes() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]string, 0, len(reducers))
	for k := range reducers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func dispatch(s *Session, e Event) Change {
	regMu.RLock()
	fns := reducers[e.Type]
	regMu.RUnlock()
	if len(fns) == 0 {
		return Change{Unhandled: true}
	}
	s.bumpLive(e.Type)
	from := s.JournalPos()
	var ch Change
	for _, fn := range fns {
		ch = ch.Merge(fn(s, e))
	}
	return s.typed(ch, from)
}

// Apply applies a durable event. It is idempotent by sequence: events at
// or below the cursor are ignored. An event past a gap is buffered and the
// Change reports the gap; once the missing events arrive (backfill), the
// buffered ones apply in order. Ephemeral events (sequence 0) are routed to
// ApplyEphemeral.
func (s *Session) Apply(e Event) Change {
	if e.Sequence <= 0 {
		return s.ApplyEphemeral(e)
	}
	if e.Sequence <= s.cursor {
		return Change{Duplicate: true}
	}
	if s.cursor > 0 && e.Sequence > s.cursor+1 {
		if _, dup := s.pending[e.Sequence]; dup {
			return Change{Duplicate: true}
		}
		s.pending[e.Sequence] = e
		return Change{Gap: &Gap{After: s.cursor, Got: s.firstPending()}}
	}
	ch := dispatch(s, e)
	s.cursor = e.Sequence
	// Drain buffered events that are now contiguous.
	for {
		next, ok := s.pending[s.cursor+1]
		if !ok {
			break
		}
		delete(s.pending, next.Sequence)
		ch = ch.Merge(dispatch(s, next))
		s.cursor = next.Sequence
	}
	if len(s.pending) > 0 {
		ch.Gap = &Gap{After: s.cursor, Got: s.firstPending()}
	}
	return ch
}

func (s *Session) firstPending() int64 {
	var min int64
	for k := range s.pending {
		if min == 0 || k < min {
			min = k
		}
	}
	return min
}

// PendingGap reports a gap still waiting for backfill.
func (s *Session) PendingGap() *Gap {
	if len(s.pending) == 0 {
		return nil
	}
	return &Gap{After: s.cursor, Got: s.firstPending()}
}

// SkipGap gives up on missing sequences (for example after the daemon
// pruned them): buffered events apply and the cursor moves on.
func (s *Session) SkipGap() Change {
	var ch Change
	for len(s.pending) > 0 {
		first := s.firstPending()
		e := s.pending[first]
		delete(s.pending, first)
		ch = ch.Merge(dispatch(s, e))
		s.cursor = first
	}
	return ch
}

// ApplyEphemeral applies a live signal (message.delta, tool.output,
// agent.progress, agent.thinking …). Ephemeral events cannot be replayed;
// the overlay they build is discarded when the durable record arrives.
func (s *Session) ApplyEphemeral(e Event) Change {
	return dispatch(s, e)
}
