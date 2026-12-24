package state

import "testing"

// AGENT-16 (feature team_plan_wait): subagent.plan_approval says that a
// teammate awaits its lead's answer to a plan (Claude Code's `awaiting
// approval`); a stopped teammate (subagent.completed with left_team and
// stopped_by, feature teammate_left) no longer does and is off its team.
func TestTeammateAwaitingPlanAndStopped(t *testing.T) {
	s := load(t)
	s.Apply(durable(1, "subagent.started", obj{"child_session_id": "ses_m", "call_id": "c1", "teammate": true, "name": "mate", "run": 1}))
	c := s.Agents().byID["ses_m"]
	if c == nil || !c.Teammate || c.AwaitingPlan {
		t.Fatalf("teammate = %+v", c)
	}
	s.Apply(durable(2, "subagent.completed", obj{"child_session_id": "ses_m", "status": "completed", "run": 1}))
	if ch := s.Apply(durable(3, "subagent.plan_approval", obj{"child_session_id": "ses_m", "awaiting": true, "request_id": "plan_approval-1@mate@session-12345678"})); !ch.Workers || !c.AwaitingPlan {
		t.Fatalf("awaiting: change %+v, teammate %+v", ch, c)
	}
	if !s.Agents().TeamActive() {
		t.Fatal("an idle teammate that awaits approval is on the team")
	}
	s.Apply(durable(4, "subagent.plan_approval", obj{"child_session_id": "ses_m", "awaiting": false}))
	if c.AwaitingPlan {
		t.Fatal("the wait ended")
	}
	s.Apply(durable(5, "subagent.plan_approval", obj{"child_session_id": "ses_m", "awaiting": true}))
	s.Apply(durable(6, "subagent.completed", obj{"child_session_id": "ses_m", "status": "cancelled", "run": 1, "stopped_by": "client", "left_team": true}))
	if c.AwaitingPlan || !c.LeftTeam || c.StoppedBy != "client" || s.Agents().TeamActive() {
		t.Fatalf("a stopped teammate: %+v", c)
	}
	// An event for an agent nobody knows changes nothing.
	if ch := s.Apply(durable(7, "subagent.plan_approval", obj{"child_session_id": "ses_x", "awaiting": true})); ch.Workers {
		t.Fatalf("unknown child: %+v", ch)
	}
}
