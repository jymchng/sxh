package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/teams"
)

// AGENT-16 (Claude Code 2.1.337, bundle ONr: the kill of an in-process
// teammate): agent.cancel on a teammate, idle or working, takes it off
// its team. The team file and team.updated lose the member, its run
// ends for the clients (subagent.completed with left_team and stopped_by), mail to it
// no longer starts a turn, its tasks keep their owner and the lead's
// mailbox gets nothing.
func TestAgentTeamsStopTeammate(t *testing.T) {
	h := start(t, teamsOn, func(c *config.Config) { c.Tools.OptIn = []string{"TaskCreate"} })
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "idler", "Wait", "HOLD wait for instructions")),
			calls(spawnCall("c2", "worker", "Write", "WRITE the file")),
			text("spawned"),
		}},
		{Name: "tell", Match: "^tell$", Steps: []fake.ScriptStep{
			calls(messageCall("n1", "idler", "more", "MORE work for you")), text("told"),
		}},
		{Name: "idler", Match: `^<teammate-message teammate_id="team-lead" summary="Wait">`, Steps: []fake.ScriptStep{
			calls(teamToolCall("t1", "TaskCreate", map[string]any{"subject": "Idler task", "description": "d"})),
			calls(teamToolCall("t2", "TaskUpdate", map[string]any{"taskId": "1", "status": "in_progress"})),
			text("ready"),
		}},
		{Name: "worker", Match: `^<teammate-message teammate_id="team-lead" summary="Write">`, Steps: []fake.ScriptStep{
			calls(toolCall("w1", "Write", map[string]any{"file_path": "never.txt", "content": "x\n"})), text("written"),
		}},
		{Name: "assigned", Match: `task_assignment`, Steps: []fake.ScriptStep{text("mine")}},
		{Name: "more", Match: `MORE work`, Steps: []fake.ScriptStep{text("on it")}},
		{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	kids := h.children(sid)
	if len(kids) != 2 {
		t.Fatalf("children = %v", kids)
	}
	idler, worker := kids[0], kids[1]
	if strings.Contains(h.config(worker)["teammate"], "idler") {
		idler, worker = worker, idler
	}
	// The idler reads its own task assignment in a second turn, then
	// stays idle: two idle notifications.
	h.eventually("the idler is idle", func() bool { return len(h.events(sid, "team.message")) == 2 })
	h.eventually("the worker's prompt", func() bool { return len(h.events(worker, "permission.requested")) == 1 })
	members := func() string {
		evs := h.events(sid, "team.updated")
		var names []string
		for _, m := range payload(evs[len(evs)-1])["members"].([]any) {
			names = append(names, m.(map[string]any)["name"].(string))
		}
		return strings.Join(names, ",")
	}
	if got := members(); got != "team-lead,idler,worker" && got != "team-lead,worker,idler" {
		t.Fatalf("members before the stops: %s", got)
	}
	lastCompleted := func(child string) map[string]any {
		var last map[string]any
		for _, e := range h.events(sid, "subagent.completed") {
			if p := payload(e); p["child_session_id"] == child {
				last = p
			}
		}
		return last
	}
	mailBefore := len(h.events(sid, "team.message"))

	// The idle teammate.
	res, err := h.c.AgentCancel(h.ctx, idler)
	if err != nil || !res.Cancelled || res.Status != "cancelled" {
		t.Fatalf("agent.cancel on an idle teammate = %+v, %v", res, err)
	}
	if got := members(); got != "team-lead,worker" {
		t.Fatalf("members after stopping the idle teammate: %s", got)
	}
	if p := lastCompleted(idler); p["status"] != "cancelled" || p["stopped_by"] != "client" || p["left_team"] != true {
		t.Fatalf("the idle teammate's subagent.completed: %v", p)
	}
	cfg := string(mustRead(t, findFile(t, h.d.Dir, "teams/"+teams.Name(sid)+"/config.json")))
	if strings.Contains(cfg, `"name": "idler"`) || !strings.Contains(cfg, `"name": "worker"`) {
		t.Fatalf("team file after the stop: %s", cfg)
	}
	// A second stop finds nothing to stop.
	if res, err := h.c.AgentCancel(h.ctx, idler); err != nil || res.Cancelled {
		t.Fatalf("second agent.cancel = %+v, %v", res, err)
	}
	// Its task keeps its owner, and the lead was sent nothing.
	if task := string(mustRead(t, findFile(t, h.d.Dir, "tasks/"+teams.Name(sid)+"/1.json"))); !strings.Contains(task, `"owner": "idler"`) && !strings.Contains(task, `"owner":"idler"`) {
		t.Fatalf("the stopped teammate's task: %s", task)
	}

	// The working teammate: its turn is stopped and it leaves too.
	res, err = h.c.AgentCancel(h.ctx, worker)
	if err != nil || !res.Cancelled {
		t.Fatalf("agent.cancel on a working teammate = %+v, %v", res, err)
	}
	h.eventually("the worker's run ended", func() bool {
		p := lastCompleted(worker)
		return p != nil && p["stopped_by"] == "client" && p["left_team"] == true
	})
	if got := members(); got != "team-lead" {
		t.Fatalf("members after both stops: %s", got)
	}
	if n := len(h.events(sid, "team.message")); n != mailBefore {
		t.Fatalf("the lead got mail about the stops (%d → %d)", mailBefore, n)
	}
	if strings.Contains(h.peerText(), "teammate_terminated") {
		t.Fatalf("a stop is not a shutdown: %s", h.peerText())
	}
	// Mail to a stopped teammate reaches nobody.
	h.waitTurn(sid, h.submitIdle(sid, "tell"), "COMPLETED")
	if n := len(h.d.Fake().RequestsFor("more")); n != 0 {
		t.Fatalf("a stopped teammate took a turn")
	}
}

// AGENT-16 (Claude Code 2.1.337, the in-process runner): a teammate
// whose work a person interrupts goes back to idle and stays on the
// team; the lead gets an idle notification with idleReason
// "interrupted" and no result.
func TestAgentTeamsInterruptedIdle(t *testing.T) {
	h := start(t, teamsOn)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "worker", "Write", "WRITE the file")), text("spawned"),
		}},
		{Name: "worker", Match: `^<teammate-message teammate_id="team-lead" summary="Write">`, Steps: []fake.ScriptStep{
			calls(toolCall("w1", "Write", map[string]any{"file_path": "never.txt", "content": "x\n"})), text("written"),
		}},
		{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	worker := h.children(sid)[0]
	h.eventually("the worker's prompt", func() bool { return len(h.events(worker, "permission.requested")) == 1 })
	if _, err := h.c.TurnCancel(h.ctx, worker, h.lastTurn(worker)); err != nil {
		t.Fatal(err)
	}
	h.eventually("the interrupted idle notification", func() bool {
		return strings.Contains(h.peerText(), `\"idleReason\":\"interrupted\"`) || strings.Contains(h.peerText(), `"idleReason":"interrupted"`)
	})
	evs := h.events(sid, "team.updated")
	if members := payload(evs[len(evs)-1])["members"].([]any); len(members) != 2 {
		t.Fatalf("an interrupted teammate left the team: %v", members)
	}
	for _, e := range h.events(sid, "subagent.completed") {
		if p := payload(e); p["left_team"] != nil || p["stopped_by"] != nil {
			t.Fatalf("an interrupted teammate is still on the team: %v", p)
		}
	}
}
