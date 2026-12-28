package state

import "time"

// Turn lifecycle events. Today's daemon reuses turn.completed with
// status WAITING_FOR_APPROVAL / RUNNING for approval-window transitions
// (audit B1), so every reducer keys on payload.status, not on the type.

func init() {
	Register("turn.started", reduceTurnStarted)
	for _, typ := range []string{"turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted"} {
		Register(typ, reduceTurnFinished)
	}
	Register("turn.status_changed", reduceTurnStatusChanged)
	Register("turn.queued", reduceTurnQueued)
	Register("agent.started", reduceAgentStarted)
	Register("agent.completed", reduceNoop)
	Register("agent.failed", reduceAgentFailed)
}

func reduceNoop(*Session, Event) Change { return Change{} }

func (s *Session) mergeFetchedTurn(e Event) *Turn {
	if e.Turn != nil && e.Turn.ID != "" {
		t := *e.Turn
		return s.putTurn(&t)
	}
	return nil
}

func reduceTurnStarted(s *Session, e Event) Change {
	var p struct {
		TurnID string `json:"turn_id"`
		Source string `json:"source"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	t := s.mergeFetchedTurn(e)
	if t == nil {
		t = s.ensureTurn(p.TurnID, e.At())
	}
	t.noteSource(p.Source)
	if !IsTerminalTurn(t.Status) {
		t.Status = TurnRunning
	}
	if t.StartedAt == nil {
		at := e.At()
		t.StartedAt = &at
	}
	if !IsTerminalTurn(t.Status) {
		at := e.Received
		if at.IsZero() {
			at = e.At()
		}
		s.noteCallStart(t.ID, at)
	}
	t.QueuePos = 0
	s.touchTurn(t)
	s.info.CurrentTurnID = t.ID
	return Change{Turns: true, Session: true}
}

// applyTurnStatus moves a turn to status and handles terminal cleanup.
func (s *Session) applyTurnStatus(t *Turn, status, errText string, at time.Time) {
	if status == "" {
		return
	}
	// Never move a finished turn back (stale or replayed transitions).
	if IsTerminalTurn(t.Status) && !IsTerminalTurn(status) {
		return
	}
	t.Status = status
	if errText != "" {
		t.Error = errText
	}
	t.UpdatedAt = at
	s.touchTurn(t)
	switch {
	case IsTerminalTurn(status) || status == TurnInterrupted:
		if t.CompletedAt == nil {
			c := at
			t.CompletedAt = &c
		}
		s.endTurn(t, at)
		s.logTurn(t.ID, true)
	case status == TurnRunning || status == TurnWaitingForApproval || status == TurnWaitingForInput:
		if t.StartedAt == nil {
			st := at
			t.StartedAt = &st
		}
		t.QueuePos = 0
		s.info.CurrentTurnID = t.ID
	}
}

func statusFromType(typ string) string {
	switch typ {
	case "turn.completed":
		return TurnCompleted
	case "turn.failed":
		return TurnFailed
	case "turn.cancelled":
		return TurnCancelled
	case "turn.interrupted":
		return TurnInterrupted
	}
	return ""
}

func reduceTurnFinished(s *Session, e Event) Change {
	var p struct {
		TurnID string `json:"turn_id"`
		Status string `json:"status"`
		Error  string `json:"error"`
		Result string `json:"result"`
		By     string `json:"interrupted_by"`
		// Claude Code's text of a provider failure (turn.failed).
		ErrorMessage string `json:"error_message"`
		ErrorAPI     string `json:"error_api"`
		ErrorStatus  string `json:"error_status"`
		ErrorType    string `json:"error_type"`
		RequestID    string `json:"error_request_id"`
		Refusal      string `json:"error_refusal"`
		ErrorCode    string `json:"error_code"`
		PromptHook   string `json:"prompt_hook"`
		ErrorClass   string `json:"error_class"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	t := s.mergeFetchedTurn(e)
	if t == nil {
		t = s.ensureTurn(p.TurnID, e.At())
	}
	if p.By != "" {
		if t.Metadata == nil {
			t.Metadata = map[string]string{}
		}
		t.Metadata[MetaInterruptedBy] = p.By
	}
	status := p.Status
	if status == "" {
		status = statusFromType(e.Type)
	}
	if p.Result != "" {
		t.Result = p.Result
	}
	if p.ErrorMessage != "" {
		t.ErrorMessage = p.ErrorMessage
	}
	for k, v := range map[string]string{"error_api": p.ErrorAPI, "error_status": p.ErrorStatus, "error_type": p.ErrorType, "error_request_id": p.RequestID, "error_refusal": p.Refusal, "error_code": p.ErrorCode, "prompt_hook": p.PromptHook, "error_class": p.ErrorClass} {
		if v != "" {
			if t.Metadata == nil {
				t.Metadata = map[string]string{}
			}
			t.Metadata[k] = v
		}
	}
	s.applyTurnStatus(t, status, p.Error, e.At())
	return Change{Turns: true, Stream: true, Session: true}
}

// reduceTurnStatusChanged handles the contract event
// turn.status_changed {turn_id, from, to, reason}.
func reduceTurnStatusChanged(s *Session, e Event) Change {
	var p struct {
		TurnID string `json:"turn_id"`
		From   string `json:"from"`
		To     string `json:"to"`
		Status string `json:"status"`
		Reason string `json:"reason"`
		Error  string `json:"error"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	t := s.mergeFetchedTurn(e)
	if t == nil {
		t = s.ensureTurn(p.TurnID, e.At())
	}
	to := p.To
	if to == "" {
		to = p.Status
	}
	if p.Reason != "" {
		t.StatusReason = p.Reason
	}
	s.applyTurnStatus(t, to, p.Error, e.At())
	return Change{Turns: true, Stream: true, Session: true}
}

// reduceTurnQueued handles the contract event turn.queued {turn_id, position}.
func reduceTurnQueued(s *Session, e Event) Change {
	var p struct {
		TurnID   string `json:"turn_id"`
		Position int    `json:"position"`
		Source   string `json:"source"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	t := s.mergeFetchedTurn(e)
	if t == nil {
		t = s.ensureTurn(p.TurnID, e.At())
	}
	t.noteSource(p.Source)
	if !IsTerminalTurn(t.Status) && t.Status != TurnRunning {
		t.Status = TurnQueued
	}
	t.QueuePos = p.Position
	s.touchTurn(t)
	return Change{Turns: true}
}

func reduceAgentStarted(s *Session, e Event) Change {
	var p struct {
		TurnID   string `json:"turn_id"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	_ = e.Decode(&p)
	if p.Provider != "" {
		s.provider = p.Provider
	}
	if p.Model != "" {
		s.model = p.Model
	}
	if t := s.turns[p.TurnID]; t != nil {
		t.Provider, t.Model = p.Provider, p.Model
		s.touchTurn(t)
	}
	return Change{Session: true, Turns: true}
}

func reduceAgentFailed(s *Session, e Event) Change {
	var p struct {
		TurnID string `json:"turn_id"`
		Error  string `json:"error"`
	}
	_ = e.Decode(&p)
	if t := s.turns[p.TurnID]; t != nil && p.Error != "" && t.Error == "" {
		t.Error = p.Error
		s.touchTurn(t)
	}
	return Change{Turns: true}
}
