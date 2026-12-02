package state

import "testing"

// turn.steer_accepted adds pending input; turn.steered removes it; a
// finished turn's leftovers are no longer pending (they became a queued
// turn).
func TestPendingSteers(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	if ch := s.Apply(durable(12, "turn.steer_accepted", obj{"turn_id": "t1", "input_id": "i1", "input": "left"})); !ch.Any() {
		t.Fatal("steer_accepted changed nothing")
	}
	s.Apply(durable(13, "turn.steer_accepted", obj{"turn_id": "t1", "input_id": "i2", "input": "then right"}))
	ps := s.PendingSteers()
	if len(ps) != 2 || ps[0].Input != "left" || ps[1].InputID != "i2" {
		t.Fatalf("pending = %+v", ps)
	}
	s.Apply(withItem(durable(14, "message.created", obj{"item_id": "u1", "turn_id": "t1", "type": ItemUser}),
		item("u1", "t1", ItemUser, 14, obj{"text": "left", "steered": true, "input_id": "i1"})))
	s.Apply(durable(15, "turn.steered", obj{"turn_id": "t1", "input_id": "i1", "item_id": "u1"}))
	if ps := s.PendingSteers(); len(ps) != 1 || ps[0].InputID != "i2" {
		t.Fatalf("after steered = %+v", ps)
	}
	if ch := s.Apply(durable(16, "turn.steered", obj{"input_id": "nope"})); ch.Any() {
		t.Errorf("unknown input changed state: %+v", ch)
	}
	s.Apply(durable(17, "turn.completed", obj{"turn_id": "t1", "status": TurnCompleted}))
	if ps := s.PendingSteers(); len(ps) != 0 {
		t.Fatalf("leftovers of a finished turn still pending: %+v", ps)
	}
}

// process.output with a shell_id streams into a live "!" command until its
// user_shell item lands; output of other processes is ignored.
func TestLiveShell(t *testing.T) {
	s := loaded(t, 10)
	if ch := s.ApplyEphemeral(ephemeral(11, "process.output", obj{"process_id": "p1", "chunk": "x"})); ch.Any() {
		t.Fatalf("process output without shell_id: %+v", ch)
	}
	s.ApplyEphemeral(ephemeral(11, "process.output", obj{"shell_id": "sh1", "command": "make", "started": true}))
	s.ApplyEphemeral(ephemeral(12, "process.output", obj{"shell_id": "sh1", "stream": "stdout", "chunk": "ok\n"}))
	l := s.LiveShell("sh1")
	if l == nil || l.Command != "make" || l.Output != "ok\n" || len(s.LiveShells()) != 1 {
		t.Fatalf("live = %+v", l)
	}
	s.Apply(durable(11, "user_shell.deferred", obj{"shell_id": "sh1", "command": "make"}))
	if !s.LiveShell("sh1").Deferred {
		t.Fatal("not deferred")
	}
	s.Apply(withItem(durable(12, "message.created", obj{"item_id": "it1", "type": ItemUserShell}),
		item("it1", "", ItemUserShell, 12, obj{"shell_id": "sh1", "command": "make", "stdout": "ok\n", "exit_code": 0})))
	if s.LiveShell("sh1") != nil {
		t.Fatal("live shell kept after its item")
	}
	if ch := s.ApplyEphemeral(ephemeral(15, "process.output", obj{"shell_id": "sh1", "chunk": "late"})); ch.Any() || s.LiveShell("sh1") != nil {
		t.Fatal("late chunk revived the live shell")
	}
}
