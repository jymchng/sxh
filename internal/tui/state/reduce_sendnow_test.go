package state

import "testing"

// COMP-41: the turn send now is about to cancel is marked interrupted_by
// send_now from the turn.send_now event, before turn.cancelled.
func TestSendNowCancelMarksTurn(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	if ch := s.Apply(ephemeral(12, "turn.send_now", obj{"turn_id": "t1", "outcome": "moved"})); ch.Turns || s.Turn("t1").CutBySendNow() {
		t.Fatalf("a move marked the turn: %+v", ch)
	}
	for _, outcome := range []string{"fell_back_to_cancel", "stopped_for_commands"} {
		s := loaded(t, 10)
		s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
		ch := s.Apply(ephemeral(12, "turn.send_now", obj{"turn_id": "t1", "outcome": outcome}))
		if !ch.Turns || !s.Turn("t1").CutBySendNow() {
			t.Fatalf("%s: change %+v, turn %+v", outcome, ch, s.Turn("t1"))
		}
	}
	if ch := s.Apply(ephemeral(13, "turn.send_now", obj{"turn_id": "nope", "outcome": "fell_back_to_cancel"})); ch.Any() {
		t.Errorf("unknown turn: %+v", ch)
	}
}
