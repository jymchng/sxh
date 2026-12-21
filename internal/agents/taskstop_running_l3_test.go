package agents_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/teams"
)

// Claude Code 2.1.351 to 2.1.353 (captures cc-2.1.353/task-stop-unknown):
// TaskStop with an id that names nothing lists what runs, named agents
// by name, then the other background agents as "<agent id>
// (<description>)", each list a sentence after "No task found with ID:
// <id>".
func TestTaskStopUnknownIDListsRunningAgents(t *testing.T) {
	h := start(t)
	named, _ := json.Marshal(map[string]any{"description": "named one", "prompt": "HELDNAMED go", "name": "helper", "run_in_background": true})
	stop, _ := json.Marshal(map[string]any{"task_id": "nosuch"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "bg first", "HELDBG go", true)),
			calls(fake.ToolCall{ID: "c2", Name: "Agent", Args: named}),
			calls(fake.ToolCall{ID: "c3", Name: "TaskStop", Args: stop}),
			text("done"),
		}},
		{Name: "bg", Match: "^HELDBG", Steps: []fake.ScriptStep{{Text: []string{"bg report"}, Hold: "bg"}}},
		{Name: "named", Match: "^HELDNAMED", Steps: []fake.ScriptStep{{Text: []string{"named report"}, Hold: "named"}}},
		{Name: "notice", Match: "task-notification", Steps: []fake.ScriptStep{text("noted")}, Then: "repeat_last"},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	started := h.events(sid, "subagent.started")
	if len(started) != 2 {
		t.Fatalf("subagent.started %v", started)
	}
	bgID, _ := payload(started[0])["child_session_id"].(string)
	reqs := h.d.Fake().RequestsFor("parent")
	got := toolResultText(reqs[3].Messages[len(reqs[3].Messages)-1])
	want := "No task found with ID: nosuch. Named agents running or waiting: helper. Background agents running or waiting: " + bgID + " (bg first)"
	if !strings.Contains(got, want) {
		t.Fatalf("TaskStop result %q\nwant %q", got, want)
	}
	h.d.Fake().Release("bg")
	h.d.Fake().Release("named")
}

// With agent teams on (captures cc-2.1.353/task-stop-unknown, ts4):
// teammates come first, as "Running teammates: <name>@<team>, …", before
// the background agents.
func TestTaskStopUnknownIDListsTeammates(t *testing.T) {
	h := start(t, teamsOn)
	stop, _ := json.Marshal(map[string]any{"task_id": "nosuch"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "mate", "team one", "HELDMATE go")),
			calls(spawnCall("c2", "mate2", "team two", "HELDMATE go")),
			calls(taskCall("c3", "bg first", "HELDBG go", true)),
			calls(fake.ToolCall{ID: "c4", Name: "TaskStop", Args: stop}),
			text("done"),
		}},
		{Name: "mate", Match: `HELDMATE`, Steps: []fake.ScriptStep{{Text: []string{"mate report"}, Hold: "mate"}}, Then: "repeat_last"},
		{Name: "bg", Match: "^HELDBG", Steps: []fake.ScriptStep{{Text: []string{"bg report"}, Hold: "bg"}}},
		{Name: "other", Match: ".", Steps: []fake.ScriptStep{text("ok")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	var bgID string
	for _, e := range h.events(sid, "subagent.started") {
		if p := payload(e); p["description"] == "bg first" {
			bgID, _ = p["child_session_id"].(string)
		}
	}
	team := teams.Name(sid)
	got := toolResultText(h.req("lead", 4).Messages[len(h.req("lead", 4).Messages)-1])
	want := "No task found with ID: nosuch. Running teammates: mate@" + team + ", mate2@" + team +
		". Background agents running or waiting: " + bgID + " (bg first)"
	if !strings.Contains(got, want) {
		t.Fatalf("TaskStop result %q\nwant %q", got, want)
	}
	h.d.Fake().Release("mate")
	h.d.Fake().Release("bg")
}
