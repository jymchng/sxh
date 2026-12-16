package application

import (
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
)

// SessionState is the runtime state the daemon keeps for one live
// session (PERF-DMN-10): what every model call, tool call and
// session.context read would otherwise rebuild from SQLite and the file
// system. SQLite stays the durable record: every write goes to it at
// once (owner decision O-DMN-1), and the state is either updated by the
// same write or checks, when it is read, that what it holds is still
// what the database and the files say:
//
//   - the mapped history (messages): append-only, checked against the
//     viewed items at every use and rebuilt on rewind, compaction, fork
//     or a content rewrite (agent.MessageCache, PERF-DMN-12);
//   - the session row and the settings snapshot are memoized for one
//     model call or one tool call (callScope, PERF-DMN-11) under the
//     state generation (stateGen), which every writer of what they are
//     built from bumps.
//
// States are created on first use and dropped with their session.
type SessionState struct {
	ID string
	// Messages is the session's mapped history.
	Messages agent.MessageCache

	mu sync.Mutex
	// activated are the session's on-demand instruction files
	// (instruction_activations), in activation order, once loaded;
	// actGen counts the activations written (a load that overlapped
	// one is not kept).
	activated       []activation
	activatedLoaded bool
	actGen          uint64

	// prompt is the session's request preview and context report,
	// with the key of the inputs they were built from (promptstate.go).
	prompt *promptEntry

	// cur is the call scope of the session's running model or tool
	// call (nil between turns).
	cur atomic.Pointer[callScope]
	// last is the call scope that ran last, after the turn ended (the
	// one event listeners read through, listenerScope).
	last atomic.Pointer[callScope]

	// row is the session row (a private copy) read while the database's
	// cached rows were at rowGen (DB.RowsGen): every write of a session
	// row changes it, so the copy is what a read would return while it
	// is unchanged (PERF-DMN-11: every reader of a live session, a hook
	// of a call, an event listener or a watcher, shares it).
	rowMu  sync.Mutex
	row    *session.Session
	rowGen uint64
}

// cachedRow returns a copy of the session row read under gen.
func (st *SessionState) cachedRow(gen uint64) *session.Session {
	st.rowMu.Lock()
	defer st.rowMu.Unlock()
	if st.row == nil || st.rowGen != gen {
		return nil
	}
	return cloneSession(st.row)
}

func (st *SessionState) storeRow(sess *session.Session, gen uint64) {
	cp := cloneSession(sess)
	st.rowMu.Lock()
	st.row, st.rowGen = cp, gen
	st.rowMu.Unlock()
}

// activation is one row of instruction_activations.
type activation struct {
	path string
	at   int64
}

// activatedPaths returns the session's activated instruction files in
// activation order (ORDER BY activated_at, rowid), read from SQLite
// once and then kept up to date by recordActivations.
func (s *Services) activatedPaths(ctx context.Context, sessionID string) []string {
	st := s.sessionState(sessionID)
	st.mu.Lock()
	if st.activatedLoaded {
		out := make([]string, len(st.activated))
		for i, a := range st.activated {
			out[i] = a.path
		}
		st.mu.Unlock()
		return out
	}
	gen := st.actGen
	st.mu.Unlock()
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT path, activated_at FROM instruction_activations WHERE session_id = ? ORDER BY activated_at, rowid`, sessionID)
	if err != nil {
		return nil
	}
	var list []activation
	var out []string
	for rows.Next() {
		var a activation
		if rows.Scan(&a.path, &a.at) == nil {
			list = append(list, a)
			out = append(out, a.path)
		}
	}
	if rows.Close() != nil || rows.Err() != nil {
		return out
	}
	st.mu.Lock()
	if st.actGen == gen && !st.activatedLoaded {
		st.activated, st.activatedLoaded = list, true
	}
	st.mu.Unlock()
	return out
}

// recordActivations adds activations just committed (INSERT OR IGNORE:
// a path already activated keeps its place).
func (s *Services) recordActivations(sessionID string, fresh []activation) {
	st := s.sessionState(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.actGen++
	if !st.activatedLoaded {
		return
	}
	for _, a := range fresh {
		if slices.ContainsFunc(st.activated, func(b activation) bool { return b.path == a.path }) {
			continue
		}
		// After every row activated at or before it (rowid order for
		// equal times).
		i := len(st.activated)
		for i > 0 && st.activated[i-1].at > a.at {
			i--
		}
		st.activated = slices.Insert(st.activated, i, a)
	}
}

// maxSessionStates bounds the states kept (live sessions are few; past
// the bound the states start over, which costs one rebuild each).
const maxSessionStates = 512

// sessionStates holds the SessionState of each session used.
type sessionStates struct {
	mu sync.Mutex
	m  map[string]*SessionState
	// inputs are the modules' parts of the preview key; promptGen
	// counts changes of in-memory state without a counter of its own
	// (promptstate.go).
	inputs    []PromptInput
	promptGen atomic.Uint64
}

// sessionState returns the state of a session, creating it.
func (s *Services) sessionState(id string) *SessionState {
	st := &s.states
	st.mu.Lock()
	defer st.mu.Unlock()
	if ss := st.m[id]; ss != nil {
		return ss
	}
	if st.m == nil || len(st.m) >= maxSessionStates {
		st.m = map[string]*SessionState{}
	}
	ss := &SessionState{ID: id}
	st.m[id] = ss
	return ss
}

// existingState returns the state of a session if it has one.
func (s *Services) existingState(id string) *SessionState {
	s.states.mu.Lock()
	defer s.states.mu.Unlock()
	return s.states.m[id]
}

// dropSessionState forgets a session's state (deleted sessions).
func (s *Services) dropSessionState(id string) {
	s.states.mu.Lock()
	delete(s.states.m, id)
	s.states.mu.Unlock()
}

// ForgetSessionStates drops every session's runtime state: the next use
// rebuilds it from SQLite and the files. Tests compare what the states
// give with a rebuild (PERF-DMN-10, -12).
func (s *Services) ForgetSessionStates() {
	s.states.mu.Lock()
	s.states.m = nil
	s.states.mu.Unlock()
}

// callScope is the state of one model call or one tool call of a
// session's turn (PERF-DMN-11), carried by the context the loop hands
// to every hook of the call (agent.Config.CallScope): what the hooks
// derive from the session row and the settings files is worked out once
// per call instead of once per hook. Each value is kept with the
// generation it was read under (stateGen); a write of a session row or
// a trust record, a settings file reloaded or updated, a session held
// at its settings or released (ConfigChange), a configuration
// selection dropped (session.configure) or a trust decision changes it,
// and the next read works the value out again, so every reader sees
// what it saw before the scope existed except for an outside edit that
// lands during the call, which counts from the next call (the rule:
// settings, skill and CLAUDE.md edits take effect at the next model
// call at the latest).
type callScope struct {
	sessionID string

	mu       sync.Mutex
	settings map[string]scopedSnapshot // by workspace
}

// cloneSession copies a session row (callers may change what they get).
func cloneSession(s *session.Session) *session.Session {
	cp := *s
	cp.Config = maps.Clone(s.Config)
	cp.Metadata = maps.Clone(s.Metadata)
	return &cp
}

type scopedSnapshot struct {
	snap *settings.Snapshot
	gen  stateGen
}

// stateGen is the generation a scoped value was read under.
type stateGen struct{ rows, settings uint64 }

func (s *Services) stateGen() stateGen {
	g := stateGen{rows: s.db.RowsGen()}
	if m := s.settingsMod(); m != nil {
		g.settings = m.gen.Load()
	}
	return g
}

type callScopeKey struct{}

// withCallScope returns ctx carrying a new call scope of sessionID
// and makes it the session's current one (agent.Config.CallScope): the
// session's readers outside the hooks' context (event listeners, the
// helpers that read settings without a context) share it until the
// next call starts or the turn ends (endCallScope).
func (s *Services) withCallScope(ctx context.Context, sessionID string) context.Context {
	sc := &callScope{sessionID: sessionID}
	st := s.sessionState(sessionID)
	st.cur.Store(sc)
	st.last.Store(nil)
	return context.WithValue(ctx, callScopeKey{}, sc)
}

// withLocalScope returns ctx carrying a call scope of its own (a
// request preview), unless it carries one of the session already.
func withLocalScope(ctx context.Context, sessionID string) context.Context {
	if sc, _ := ctx.Value(callScopeKey{}).(*callScope); sc != nil && sc.sessionID == sessionID {
		return ctx
	}
	return context.WithValue(ctx, callScopeKey{}, &callScope{sessionID: sessionID})
}

// endCallScope ends the session's current call scope (its turn ended):
// reads between turns work everything out again.
func (s *Services) endCallScope(sessionID string) {
	if st := s.existingState(sessionID); st != nil {
		if sc := st.cur.Swap(nil); sc != nil {
			st.last.Store(sc)
		}
	}
}

// callScopeOf returns the call scope of sessionID: the one ctx carries,
// else the session's current one.
func (s *Services) callScopeOf(ctx context.Context, sessionID string) *callScope {
	if sessionID == "" {
		return nil
	}
	if ctx != nil {
		if sc, _ := ctx.Value(callScopeKey{}).(*callScope); sc != nil && sc.sessionID == sessionID {
			return sc
		}
	}
	if st := s.existingState(sessionID); st != nil {
		return st.cur.Load()
	}
	return nil
}

// Counters for the guard tests (StateCounters).
var scopeComputed, scopeHits, scopeSessionReads, scopeSessionHits atomic.Int64

// StateCounters counts the session reads and settings snapshots of the
// daemon (PERF-GUARD-02): SessionReads and Snapshots are worked out
// (read through the repository, built by the settings module),
// SessionHits and SnapshotHits answered from a call scope.
type StateCounters struct {
	SessionReads, SessionHits, Snapshots, SnapshotHits int64
}

// ReadStateCounters returns the counters since the process started.
func ReadStateCounters() StateCounters {
	return StateCounters{SessionReads: scopeSessionReads.Load(), SessionHits: scopeSessionHits.Load(),
		Snapshots: scopeComputed.Load(), SnapshotHits: scopeHits.Load()}
}

// scopedSettings answers sessionSnapshot from the call scope of ctx,
// computing it once per generation.
func (m *settingsModule) scopedSettings(ctx context.Context, sessionID, workspace string, compute func() *settings.Snapshot) *settings.Snapshot {
	sc := m.s.callScopeOf(ctx, sessionID)
	if sc == nil {
		scopeComputed.Add(1)
		return compute()
	}
	gen := m.s.stateGen()
	sc.mu.Lock()
	v, ok := sc.settings[workspace]
	sc.mu.Unlock()
	if ok && v.gen == gen {
		scopeHits.Add(1)
		return v.snap
	}
	scopeComputed.Add(1)
	snap := compute()
	sc.mu.Lock()
	if sc.settings == nil {
		sc.settings = map[string]scopedSnapshot{}
	}
	// Read under gen: a change while it ran leaves a value the next
	// read does not take.
	sc.settings[workspace] = scopedSnapshot{snap: snap, gen: gen}
	sc.mu.Unlock()
	return snap
}
