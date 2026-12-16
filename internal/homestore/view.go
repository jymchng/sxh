package homestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Incremental passes (PERF-DMN-14). The transcript mirror still syncs
// after every durable event, as it always did (owner decision O-DMN-1:
// no debounce), but a pass only reads what was written since the last
// one:
//
//   - the session's home_transcripts row is kept in memory (this module
//     is its only writer; every save writes through);
//   - the storage layer's write marks (sqlite.Marks) say whether items,
//     fact events or file snapshots were written for the session since
//     the pass last read them, so a pass that has nothing new runs no
//     query;
//   - the parent of the first new row is the last item written when no
//     conversation item changed since (no rewind, no unrewind);
//   - the request records hash only the messages that differ from the
//     previous request of the session (requests.go).
//
// The rows written are those every full pass wrote, byte for byte: a
// test runs a reference view beside the daemon's (transcript_golden_test.go),
// which does every query of a pass as before, and compares the files.

// view is one writer of the transcript files: the daemon's, or the
// reference of the golden test.
type view struct {
	// ref: the reference view (no write marks, no cached parent, every
	// message hashed). Its state lives in memory only (mem), as if it
	// were the home_transcripts row; its files end in suffix.
	ref    bool
	suffix string

	// mu guards mem (read by routes without the module lock).
	mu  sync.Mutex
	mem map[string]*transcriptState

	// requests is what was written about each session's model requests
	// (requests.go); eventMark is how far each session's events were
	// read for fact rows; seen is what the incremental passes know of
	// each session. All under the module's mu.
	requests  map[string]*requestState
	eventMark map[string]int64
	seen      map[string]*seenState
}

func newView(ref bool, suffix string) *view {
	return &view{ref: ref, suffix: suffix, mem: map[string]*transcriptState{},
		requests: map[string]*requestState{}, eventMark: map[string]int64{}, seen: map[string]*seenState{}}
}

// maxViewSessions bounds the in-memory state; past it the daemon's view
// starts over (it reads home_transcripts again).
const maxViewSessions = 4096

// seenState is what the incremental passes of one session know: the
// write marks under which the database was last read.
type seenState struct {
	// itemsRead: items were listed under itemEpoch and itemHist.
	itemsRead bool
	itemEpoch uint64
	itemHist  uint64
	// parentOK: the last item written (facts.LastItem) is the parent of
	// the next item as long as the history generation is parentHist.
	parentOK   bool
	parentHist uint64
	// eventsRead: the fact events were read under eventEpoch.
	eventsRead bool
	eventEpoch uint64
	// snapsRead: every file snapshot up to snapshot mark snaps is linked.
	snapsRead bool
	snapEpoch uint64
	snaps     uint64
	// calls names the tools of the calls written (call ID -> name).
	calls map[string]string
}

// maxSeenCalls bounds seenState.calls.
const maxSeenCalls = 4096

func (v *view) seenOf(sessionID string) *seenState {
	s := v.seen[sessionID]
	if s == nil {
		if len(v.seen) >= maxViewSessions {
			v.seen = map[string]*seenState{}
		}
		s = &seenState{}
		v.seen[sessionID] = s
	}
	return s
}

// forget drops what the view knows of a session.
func (v *view) forget(sessionID string) {
	delete(v.requests, sessionID)
	delete(v.eventMark, sessionID)
	delete(v.seen, sessionID)
	v.mu.Lock()
	delete(v.mem, sessionID)
	v.mu.Unlock()
}

// copyState returns a copy of st that shares no slice with it.
func copyState(st transcriptState) transcriptState {
	st.facts.Queued = slices.Clone(st.facts.Queued)
	st.facts.Tools = slices.Clone(st.facts.Tools)
	return st
}

// loadState returns the session's state in the daemon's view.
func (m *Module) loadState(ctx context.Context, sessionID string) (transcriptState, error) {
	return m.loadStateIn(ctx, m.view, sessionID)
}

// saveState saves the session's state in the daemon's view.
func (m *Module) saveState(ctx context.Context, sessionID string, st transcriptState) error {
	return m.saveStateIn(ctx, m.view, sessionID, st)
}

func (m *Module) loadStateIn(ctx context.Context, v *view, sessionID string) (transcriptState, error) {
	v.mu.Lock()
	if st, ok := v.mem[sessionID]; ok {
		out := copyState(*st)
		v.mu.Unlock()
		return out, nil
	}
	v.mu.Unlock()
	if v.ref {
		return transcriptState{}, nil
	}
	var st transcriptState
	var facts string
	err := m.db.QueryRowContext(ctx, `SELECT path, project, item_seq, title, mode, facts FROM home_transcripts WHERE session_id=?`, sessionID).
		Scan(&st.path, &st.project, &st.seq, &st.title, &st.mode, &facts)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	if err == nil {
		st.known = true
		_ = json.Unmarshal([]byte(facts), &st.facts)
	}
	v.keep(sessionID, st)
	return copyState(st), nil
}

func (v *view) keep(sessionID string, st transcriptState) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.mem) >= maxViewSessions && !v.ref {
		v.mem = map[string]*transcriptState{}
	}
	c := copyState(st)
	v.mem[sessionID] = &c
}

// sameState reports whether two states would write the same row.
func sameState(a, b transcriptState) bool {
	return a.path == b.path && a.project == b.project && a.seq == b.seq && a.title == b.title && a.mode == b.mode &&
		reflect.DeepEqual(a.facts, b.facts)
}

func (m *Module) saveStateIn(ctx context.Context, v *view, sessionID string, st transcriptState) error {
	if v.ref {
		st.known = true
		v.keep(sessionID, st)
		return nil
	}
	v.mu.Lock()
	saved := v.mem[sessionID]
	v.mu.Unlock()
	if saved != nil && saved.known && sameState(*saved, st) {
		// The row holds it already (updated_at aside, which nothing
		// reads): PERF-DMN-14 writes only what changed.
		return nil
	}
	facts, err := json.Marshal(st.facts)
	if err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, `
		INSERT INTO home_transcripts (session_id, path, project, item_seq, title, mode, facts, updated_at) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET path=excluded.path, project=excluded.project, item_seq=excluded.item_seq,
			title=excluded.title, mode=excluded.mode, facts=excluded.facts, updated_at=excluded.updated_at`,
		sessionID, st.path, st.project, st.seq, st.title, st.mode, string(facts), m.now().UnixMilli())
	if err != nil {
		// What the row holds now is not known: read it again next time.
		v.mu.Lock()
		delete(v.mem, sessionID)
		v.mu.Unlock()
		return err
	}
	st.known = true
	v.keep(sessionID, st)
	return nil
}

// marksOf returns the write marks of a session (zero for the reference
// view, which reads everything).
func (m *Module) marksOf(v *view, sessionID string) sqlite.SessionMarks {
	if v.ref || !m.hasMarks {
		return sqlite.SessionMarks{}
	}
	return m.marks.Session(sessionID)
}

// views returns the views a pass runs for: the daemon's, and the
// reference in the golden test.
func (m *Module) views() []*view {
	if m.shadow != nil {
		return []*view{m.view, m.shadow}
	}
	return []*view{m.view}
}
