package sqlite

import (
	"context"
	"sync"
)

// Write marks (PERF-DMN-14). A consumer that mirrors a session's rows
// after the fact (homestore) asks "was anything of this kind written for
// this session since I last read it?" before it runs a query. The marks
// answer from memory: every repository write of a marked kind raises the
// session's mark when the statement runs and again when its transaction
// ends, so
//
//   - a row a query can see has its mark raised already (the mark is
//     raised before the commit that makes the row visible), and
//   - a reader that recorded a mark and then read the database misses
//     nothing: a row it could not see yet (not committed) raises the mark
//     again when its transaction ends.
//
// A rolled back write leaves a mark too high, which only costs the
// reader one query that finds nothing. Marks start empty when the process
// starts: a reader reads the database once per session before it trusts
// them (Epoch tells it when the marks of a session were dropped, so it
// reads again). Like the row caches, the marks rely on the daemon being
// the only writer of its database (sxh.db.lock).

// maxMarkedSessions bounds the marks; past it they start over (the epoch
// changes, so every reader reads the database again once).
const maxMarkedSessions = 4096

type writeMarks struct {
	mu       sync.Mutex
	epoch    uint64
	sessions map[string]*sessionMarks
}

type sessionMarks struct {
	// item is the highest conversation item sequence written.
	item int64
	// event is the highest event sequence written; byType per type.
	event  int64
	byType map[string]int64
	// snapshots counts file_snapshots inserts (at the write and at the
	// end of its transaction).
	snapshots uint64
}

var marksByCache sync.Map // *rowCaches -> *writeMarks

func marksOf(c *rowCaches) *writeMarks {
	if v, ok := marksByCache.Load(c); ok {
		return v.(*writeMarks)
	}
	v, _ := marksByCache.LoadOrStore(c, &writeMarks{epoch: 1, sessions: map[string]*sessionMarks{}})
	return v.(*writeMarks)
}

func (w *writeMarks) sessionLocked(id string) *sessionMarks {
	s := w.sessions[id]
	if s == nil {
		if len(w.sessions) >= maxMarkedSessions {
			w.sessions = map[string]*sessionMarks{}
			w.epoch++
		}
		s = &sessionMarks{byType: map[string]int64{}}
		w.sessions[id] = s
	}
	return s
}

func (w *writeMarks) update(id string, f func(s *sessionMarks)) {
	w.mu.Lock()
	f(w.sessionLocked(id))
	w.mu.Unlock()
}

// markWrite raises a session's marks through r, now and when r's
// transaction ends.
func markWrite(r Runner, sessionID string, f func(s *sessionMarks)) {
	if sessionID == "" {
		return
	}
	apply := func(c *rowCaches) { marksOf(c).update(sessionID, f) }
	writing(r, apply, apply)()
}

// markItem records an item of a session written at seq.
func markItem(r Runner, sessionID string, seq int64) {
	markWrite(r, sessionID, func(s *sessionMarks) { s.item = max(s.item, seq) })
}

// markEvent records an event of a session written at seq.
func markEvent(r Runner, sessionID, typ string, seq int64) {
	markWrite(r, sessionID, func(s *sessionMarks) {
		s.event = max(s.event, seq)
		s.byType[typ] = max(s.byType[typ], seq)
	})
}

// markSnapshot records a file snapshot of a session.
func markSnapshot(r Runner, sessionID string) {
	markWrite(r, sessionID, func(s *sessionMarks) { s.snapshots++ })
}

// Marks reads the write marks of a database.
type Marks struct{ c *rowCaches }

// Marks returns the write marks of d.
func (d *DB) Marks() Marks { return Marks{c: d.caches} }

// MarksOf returns the write marks of the database behind a pool Runner
// (DB.SQL()); ok is false for an unknown Runner.
func MarksOf(r Runner) (Marks, bool) {
	c, _ := cachesOf(r)
	return Marks{c: c}, c != nil
}

// SessionMarks is what was written for one session since the marks
// started (zero values: nothing).
type SessionMarks struct {
	// Epoch changes when the marks were dropped: a reader that recorded
	// another epoch must read the database again.
	Epoch uint64
	// Item is the highest conversation item sequence written.
	Item int64
	// Event is the highest event sequence written.
	Event int64
	// Snapshots changes with every file snapshot written.
	Snapshots uint64
	// History changes with every change of conversation items other than
	// an append (rewind, unrewind, content rewrites, deleted or copied
	// sessions), in any session.
	History uint64
}

// Session returns the marks of a session.
func (m Marks) Session(sessionID string) SessionMarks {
	if m.c == nil {
		return SessionMarks{}
	}
	m.c.mu.Lock()
	hist := m.c.histGen
	m.c.mu.Unlock()
	w := marksOf(m.c)
	w.mu.Lock()
	defer w.mu.Unlock()
	out := SessionMarks{Epoch: w.epoch, History: hist}
	if s := w.sessions[sessionID]; s != nil {
		out.Item, out.Event, out.Snapshots = s.item, s.event, s.snapshots
	}
	return out
}

// EventOf returns the highest sequence written of an event of the given
// types for a session (0: none since the marks started) and the epoch.
func (m Marks) EventOf(sessionID string, types ...string) (seq int64, epoch uint64) {
	if m.c == nil {
		return 0, 0
	}
	w := marksOf(m.c)
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := w.sessions[sessionID]; s != nil {
		for _, t := range types {
			seq = max(seq, s.byType[t])
		}
	}
	return seq, w.epoch
}

// Forget drops a deleted session's marks.
func (m Marks) Forget(sessionID string) {
	if m.c == nil {
		return
	}
	w := marksOf(m.c)
	w.mu.Lock()
	delete(w.sessions, sessionID)
	w.epoch++
	w.mu.Unlock()
}

// HoldWrites runs fn while no write transaction of this process runs
// (it holds the write gate; after the gate's wait it runs fn anyway).
// Tests use it to read a stable database from several readers.
func (d *DB) HoldWrites(fn func()) {
	release, err := d.enter(context.Background())
	if err != nil {
		fn()
		return
	}
	defer release()
	fn()
}

// Checkpoint retention (PERF-DMN-16).
const (
	// checkpointPruneEvery is how many checkpoints of a turn are saved
	// between two prunes of its older ones.
	checkpointPruneEvery = 16
	// checkpointStageTurnLimit is agent.StageTurnLimit: the checkpoint
	// of a turn that stopped at its turn limit, kept with the newest.
	checkpointStageTurnLimit = "turn_limit"
	maxCheckpointTurns       = 1024
)

var checkpointSaves = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

// checkpointPruneDue counts a checkpoint save of a turn and reports
// whether its older checkpoints are pruned now.
func checkpointPruneDue(turnID string) bool {
	checkpointSaves.Lock()
	defer checkpointSaves.Unlock()
	if len(checkpointSaves.n) >= maxCheckpointTurns {
		checkpointSaves.n = map[string]int{}
	}
	checkpointSaves.n[turnID]++
	return checkpointSaves.n[turnID]%checkpointPruneEvery == 0
}
