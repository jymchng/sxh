package application

import (
	"context"
	"sync"
	"sync/atomic"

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
}

// maxSessionStates bounds the states kept (live sessions are few; past
// the bound the states start over, which costs one rebuild each).
const maxSessionStates = 512

// sessionStates holds the SessionState of each session used.
type sessionStates struct {
	mu sync.Mutex
	m  map[string]*SessionState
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
// (agent.Config.CallScope).
func withCallScope(ctx context.Context, sessionID string) context.Context {
	return context.WithValue(ctx, callScopeKey{}, &callScope{sessionID: sessionID})
}

// callScopeOf returns the call scope of sessionID that ctx carries.
func callScopeOf(ctx context.Context, sessionID string) *callScope {
	if ctx == nil || sessionID == "" {
		return nil
	}
	sc, _ := ctx.Value(callScopeKey{}).(*callScope)
	if sc == nil || sc.sessionID != sessionID {
		return nil
	}
	return sc
}

// scopeStats counts, for the guard tests, the settings snapshots worked
// out (scopeComputed) and answered from a call scope (scopeHits).
var scopeComputed, scopeHits atomic.Int64

// scopedSettings answers sessionSnapshot from the call scope of ctx,
// computing it once per generation.
func (m *settingsModule) scopedSettings(ctx context.Context, sessionID, workspace string, compute func() *settings.Snapshot) *settings.Snapshot {
	sc := callScopeOf(ctx, sessionID)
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
