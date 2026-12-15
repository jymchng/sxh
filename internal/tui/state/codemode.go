package state

import (
	"sort"
	"time"
)

// Code Mode's background scripts (docs/protocol/code-mode.md): the
// code_mode.script events of a session, for /tasks.

// Script is a background script.
type Script struct {
	Eval        int       `json:"eval"`
	State       string    `json:"state"`
	Outcome     string    `json:"outcome,omitempty"`
	Description string    `json:"description,omitempty"`
	Snippet     string    `json:"snippet,omitempty"`
	CallID      string    `json:"call_id,omitempty"`
	StartedAt   time.Time `json:"-"`
}

// Running reports a script still running.
func (s *Script) Running() bool { return s.State == "running" }

const scriptsKey = "code_mode.scripts"

type scriptStore struct{ byEval map[int]*Script }

func (s *Session) scriptStore() *scriptStore {
	st, _ := s.Ext(scriptsKey).(*scriptStore)
	if st == nil {
		st = &scriptStore{byEval: map[int]*Script{}}
		s.SetExt(scriptsKey, st)
	}
	return st
}

// Scripts lists the session's background scripts, oldest first.
func (s *Session) Scripts() []*Script {
	st := s.scriptStore()
	out := make([]*Script, 0, len(st.byEval))
	for _, x := range st.byEval {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Eval < out[j].Eval })
	return out
}

func init() {
	Register("code_mode.script", func(s *Session, e Event) Change {
		var x Script
		if e.Decode(&x) != nil || x.Eval == 0 {
			return Change{}
		}
		st := s.scriptStore()
		old := st.byEval[x.Eval]
		switch {
		case x.State == "running" && old != nil:
			return Change{} // it ended already
		case x.State == "running":
			x.StartedAt = e.At()
			st.byEval[x.Eval] = &x
		case old != nil:
			old.State, old.Outcome = x.State, x.Outcome
		default:
			st.byEval[x.Eval] = &x
		}
		s.Background().Rev++
		return bgChange()
	})
}
