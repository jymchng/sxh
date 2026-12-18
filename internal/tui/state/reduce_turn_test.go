package state

import (
	"slices"
	"testing"
)

func TestTurnStarted(t *testing.T) {
	s := loaded(t, 10)
	ch := s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	if !ch.Turns || !ch.Session {
		t.Errorf("change = %+v", ch)
	}
	tr := s.Turn("t1")
	if tr == nil || tr.Status != TurnRunning || tr.StartedAt == nil || !tr.StartedAt.Equal(at(11)) || !tr.CreatedAt.Equal(at(11)) {
		t.Fatalf("turn = %+v", tr)
	}
	if s.Info().CurrentTurnID != "t1" || s.ActiveTurn() != tr {
		t.Errorf("current=%q active=%+v", s.Info().CurrentTurnID, s.ActiveTurn())
	}
	// A fetched turn record is merged (input, created time).
	e := durable(12, "turn.started", obj{"turn_id": "t2"})
	e.Turn = &Turn{ID: "t2", SessionID: "ses_1", Input: "fix it", Status: TurnPending, CreatedAt: at(5)}
	s.Apply(e)
	if t2 := s.Turn("t2"); t2.Input != "fix it" || t2.Status != TurnRunning {
		t.Errorf("fetched turn = %+v", t2)
	}
	// No turn id: nothing happens.
	if ch := s.Apply(durable(13, "turn.started", obj{})); ch.Any() {
		t.Errorf("turn.started without id = %+v", ch)
	}
}

// The daemon reports approval waits as turn.completed{status} (audit B1):
// the reducer must key on payload.status, not on the event type.
func TestTurnCompletedKeyedOnStatus(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.ApplyEphemeral(ephemeral(11, "message.delta", obj{"turn_id": "t1", "delta": "thinking about it"}))

	s.Apply(durable(12, "turn.completed", obj{"turn_id": "t1", "status": TurnWaitingForApproval}))
	tr := s.Turn("t1")
	if tr.Status != TurnWaitingForApproval || tr.CompletedAt != nil {
		t.Fatalf("WAITING_FOR_APPROVAL as turn.completed: %+v", tr)
	}
	if s.ActiveTurn() != tr || s.Stream("t1") == nil {
		t.Error("approval wait ended the turn")
	}
	s.Apply(durable(13, "turn.completed", obj{"turn_id": "t1", "status": TurnRunning}))
	if tr.Status != TurnRunning || s.ActiveTurn() != tr {
		t.Fatalf("RUNNING as turn.completed: %+v", tr)
	}
	s.Apply(durable(14, "turn.completed", obj{"turn_id": "t1", "status": TurnCompleted, "result": "done"}))
	if tr.Status != TurnCompleted || tr.Result != "done" || tr.CompletedAt == nil || !tr.CompletedAt.Equal(at(14)) {
		t.Fatalf("COMPLETED: %+v", tr)
	}
	if s.ActiveTurn() != nil || s.Info().CurrentTurnID != "" || s.Stream("t1") != nil {
		t.Error("completed turn still active or streaming")
	}
}

func TestTurnTerminalTypes(t *testing.T) {
	cases := []struct {
		typ     string
		payload obj
		status  string
		err     string
	}{
		{"turn.completed", obj{"turn_id": "t1"}, TurnCompleted, ""},
		{"turn.failed", obj{"turn_id": "t1", "error": "provider exploded"}, TurnFailed, "provider exploded"},
		{"turn.failed", obj{"turn_id": "t1", "status": TurnFailed, "error": "boom"}, TurnFailed, "boom"},
		{"turn.cancelled", obj{"turn_id": "t1"}, TurnCancelled, ""},
		{"turn.interrupted", obj{"turn_id": "t1"}, TurnInterrupted, ""},
	}
	for _, c := range cases {
		t.Run(c.typ+"/"+c.status, func(t *testing.T) {
			s := loaded(t, 10)
			s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
			s.Apply(durable(12, c.typ, c.payload))
			tr := s.Turn("t1")
			if tr.Status != c.status || tr.Error != c.err || tr.CompletedAt == nil {
				t.Errorf("turn = %+v", tr)
			}
			if s.ActiveTurn() != nil {
				t.Error("ended turn still active")
			}
		})
	}
}

func TestTerminalTurnNeverReopens(t *testing.T) {
	for _, final := range []string{TurnCompleted, TurnFailed, TurnCancelled} {
		s := loaded(t, 10)
		s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
		s.Apply(durable(12, "turn.status_changed", obj{"turn_id": "t1", "to": final}))
		done := *s.Turn("t1").CompletedAt
		// Stale transitions after the end (late audit events, republished
		// approval windows) must not move the turn back.
		s.Apply(durable(13, "turn.completed", obj{"turn_id": "t1", "status": TurnRunning}))
		s.Apply(durable(14, "turn.completed", obj{"turn_id": "t1", "status": TurnWaitingForApproval}))
		s.Apply(durable(15, "turn.status_changed", obj{"turn_id": "t1", "from": final, "to": TurnRunning}))
		s.Apply(durable(16, "turn.queued", obj{"turn_id": "t1", "position": 2}))
		s.Apply(durable(17, "turn.started", obj{"turn_id": "t1"}))
		tr := s.Turn("t1")
		if tr.Status != final || !tr.CompletedAt.Equal(done) {
			t.Errorf("%s reopened: %+v", final, tr)
		}
		if s.ActiveTurn() != nil {
			t.Errorf("%s: ActiveTurn = %+v", final, s.ActiveTurn())
		}
		if len(s.QueuedTurns()) != 0 {
			t.Errorf("%s: terminal turn queued", final)
		}
	}
}

func TestTurnStatusChanged(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.Apply(durable(12, "turn.status_changed", obj{"turn_id": "t1", "from": TurnRunning, "to": TurnWaitingForInput, "reason": "ask_user"}))
	tr := s.Turn("t1")
	if tr.Status != TurnWaitingForInput || tr.StatusReason != "ask_user" || s.ActiveTurn() != tr {
		t.Errorf("waiting for input: %+v", tr)
	}
	// "status" is accepted in place of "to".
	s.Apply(durable(13, "turn.status_changed", obj{"turn_id": "t1", "status": TurnRunning}))
	if tr.Status != TurnRunning || tr.StatusReason != "ask_user" {
		t.Errorf("status key: %+v", tr)
	}
	s.Apply(durable(14, "turn.status_changed", obj{"turn_id": "t1", "to": TurnFailed, "error": "tool loop", "reason": "max_iterations"}))
	if tr.Status != TurnFailed || tr.Error != "tool loop" || tr.StatusReason != "max_iterations" {
		t.Errorf("failed: %+v", tr)
	}
	// An empty target status changes nothing.
	s.Apply(durable(15, "turn.status_changed", obj{"turn_id": "t2"}))
	if t2 := s.Turn("t2"); t2 == nil || t2.Status != "" {
		t.Errorf("stub turn = %+v", t2)
	}
}

func TestTurnQueued(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t0"}))
	s.Apply(durable(12, "turn.queued", obj{"turn_id": "t3", "position": 2}))
	s.Apply(durable(13, "turn.queued", obj{"turn_id": "t2", "position": 1}))
	s.Apply(durable(14, "turn.queued", obj{"turn_id": "t4", "position": 2})) // same position: creation order
	var ids []string
	for _, q := range s.QueuedTurns() {
		ids = append(ids, q.ID)
		if q.Status != TurnQueued {
			t.Errorf("%s status = %s", q.ID, q.Status)
		}
	}
	if !slices.Equal(ids, []string{"t2", "t3", "t4"}) {
		t.Errorf("QueuedTurns = %v", ids)
	}
	if s.Turn("t2").QueuePos != 1 || s.Turn("t3").QueuePos != 2 {
		t.Error("queue positions not recorded")
	}
	// A queued notice for the running turn keeps it running.
	s.Apply(durable(15, "turn.queued", obj{"turn_id": "t0", "position": 9}))
	if s.Turn("t0").Status != TurnRunning {
		t.Errorf("running turn re-queued: %s", s.Turn("t0").Status)
	}
	// Starting a queued turn takes it out of the queue.
	s.Apply(durable(16, "turn.completed", obj{"turn_id": "t0", "status": TurnCompleted}))
	s.Apply(durable(17, "turn.started", obj{"turn_id": "t2"}))
	if s.Turn("t2").QueuePos != 0 || s.ActiveTurn().ID != "t2" {
		t.Errorf("started turn: %+v", s.Turn("t2"))
	}
	// Dequeued (turn.queue.remove: turn.cancelled, error "dequeued").
	s.Apply(durable(18, "turn.cancelled", obj{"turn_id": "t4", "status": TurnCancelled, "error": "dequeued"}))
	ids = nil
	for _, q := range s.QueuedTurns() {
		ids = append(ids, q.ID)
	}
	if !slices.Equal(ids, []string{"t3"}) {
		t.Errorf("after start+dequeue QueuedTurns = %v", ids)
	}
	if s.Turn("t4").Status != TurnCancelled {
		t.Errorf("dequeued turn = %+v", s.Turn("t4"))
	}
}

func TestAgentStartedAndFailed(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.Apply(durable(12, "agent.started", obj{"turn_id": "t1", "provider": "openrouter", "model": "m-9"}))
	if s.Provider() != "openrouter" || s.Model() != "m-9" {
		t.Errorf("session provider/model = %q/%q", s.Provider(), s.Model())
	}
	if tr := s.Turn("t1"); tr.Provider != "openrouter" || tr.Model != "m-9" {
		t.Errorf("turn provider/model = %q/%q", tr.Provider, tr.Model)
	}
	s.Apply(durable(13, "agent.failed", obj{"turn_id": "t1", "error": "rate limited"}))
	s.Apply(durable(14, "agent.failed", obj{"turn_id": "t1", "error": "second error"}))
	if got := s.Turn("t1").Error; got != "rate limited" {
		t.Errorf("turn error = %q, want the first", got)
	}
	// A refetched turn record keeps the derived provider/model.
	e := durable(15, "turn.status_changed", obj{"turn_id": "t1", "to": TurnRunning})
	e.Turn = &Turn{ID: "t1", Status: TurnRunning, Input: "x", CreatedAt: at(11)}
	s.Apply(e)
	if tr := s.Turn("t1"); tr.Model != "m-9" || tr.Input != "x" {
		t.Errorf("merged turn lost derived fields: %+v", tr)
	}
}

func TestTurnStatusHelpers(t *testing.T) {
	for _, st := range []string{TurnCompleted, TurnFailed, TurnCancelled} {
		if !IsTerminalTurn(st) || IsActiveTurn(st) {
			t.Errorf("%s: terminal=%v active=%v", st, IsTerminalTurn(st), IsActiveTurn(st))
		}
	}
	for _, st := range []string{TurnRunning, TurnWaitingForApproval, TurnWaitingForInput, TurnPending} {
		if IsTerminalTurn(st) || !IsActiveTurn(st) {
			t.Errorf("%s: terminal=%v active=%v", st, IsTerminalTurn(st), IsActiveTurn(st))
		}
	}
	for _, st := range []string{TurnQueued, TurnInterrupted, ""} {
		if IsTerminalTurn(st) || IsActiveTurn(st) {
			t.Errorf("%q: terminal=%v active=%v", st, IsTerminalTurn(st), IsActiveTurn(st))
		}
	}
}

// Feature turn_error_request_id: turn.failed carries the failed
// response's request id into the turn's metadata (sxh -p writes it as
// the API error message's request_id, as Claude Code 2.1.351).
func TestTurnFailedRequestID(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.Apply(durable(12, "turn.failed", obj{"turn_id": "t1", "error": "x", "error_message": "Invalid API key", "error_status": "401", "error_request_id": "req_stub"}))
	if md := s.Turn("t1").Metadata; md["error_request_id"] != "req_stub" || md["error_status"] != "401" {
		t.Fatalf("metadata = %v", md)
	}
}
