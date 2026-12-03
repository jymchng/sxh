package state

import (
	"sort"
	"time"
)

// Steering ("send now", BE-B turn.steer). turn.steer_accepted {turn_id,
// input_id, input} records input waiting for the running turn's next
// tool round; turn.steered {turn_id, input_id, item_id} reports it
// delivered as a user_message item (steered: true), which the
// message.created of the same transaction adds to the transcript. Input a
// turn never took becomes one queued turn when it ends (turn.queued with
// steered_from), so a pending steer of a finished turn is no longer shown.

// PendingSteer is steered input the turn has not taken yet.
type PendingSteer struct {
	InputID  string
	TurnID   string
	Input    string
	Accepted time.Time
}

const extPendingSteers = "steer.pending"

func init() {
	Register("turn.steer_accepted", reduceSteerAccepted)
	Register("turn.steered", reduceSteered)
}

func pendingSteers(s *Session) map[string]*PendingSteer {
	m, _ := s.Ext(extPendingSteers).(map[string]*PendingSteer)
	if m == nil {
		m = map[string]*PendingSteer{}
		s.SetExt(extPendingSteers, m)
	}
	return m
}

// PendingSteers returns the input waiting for an active turn, oldest
// first.
func (s *Session) PendingSteers() []*PendingSteer {
	m, _ := s.Ext(extPendingSteers).(map[string]*PendingSteer)
	var out []*PendingSteer
	for _, p := range m {
		if t := s.Turn(p.TurnID); t != nil && IsTerminalTurn(t.Status) {
			continue // the leftovers became a queued turn
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Accepted.Equal(out[j].Accepted) {
			return out[i].Accepted.Before(out[j].Accepted)
		}
		return out[i].InputID < out[j].InputID
	})
	return out
}

func reduceSteerAccepted(s *Session, e Event) Change {
	var p struct {
		TurnID  string `json:"turn_id"`
		InputID string `json:"input_id"`
		Input   string `json:"input"`
	}
	if err := e.Decode(&p); err != nil || p.InputID == "" {
		return Change{}
	}
	pendingSteers(s)[p.InputID] = &PendingSteer{InputID: p.InputID, TurnID: p.TurnID, Input: p.Input, Accepted: e.At()}
	return Change{Stream: true}
}

func reduceSteered(s *Session, e Event) Change {
	var p struct {
		InputID string `json:"input_id"`
	}
	if err := e.Decode(&p); err != nil || p.InputID == "" {
		return Change{}
	}
	m := pendingSteers(s)
	if _, ok := m[p.InputID]; !ok {
		return Change{}
	}
	delete(m, p.InputID)
	return Change{Stream: true}
}
