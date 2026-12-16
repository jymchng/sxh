package application

import (
	"sync"

	"github.com/sxh-io/sxh/internal/runtime/agent"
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
