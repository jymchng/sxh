package agents_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/pkg/client"
)

// D352-28, D352-30 (Claude Code 2.1.352; live 2.1.353, captures
// cc-2.1.353/tool-call-markers): Claude stops its background subagent
// with TaskStop while the subagent runs one call and has another queued
// in the same response. The subagent is told that its task was stopped,
// not that the user refused its calls; the queued call does not run; the
// stop is Claude's ("was stopped by Claude"), so the subagent still takes
// its parent's messages and goes on when one tells it to.
func TestTaskStopByClaudeIsNotARefusal(t *testing.T) {
	h := start(t)
	script := func(childID string) {
		h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
			{Name: "parent", Match: "^bg$", Steps: []fake.ScriptStep{calls(taskCall("c1", "worker", "WORK", true)), text("ok")}},
			{Name: "child", Match: "^WORK$", Steps: []fake.ScriptStep{calls(
				fake.ToolCall{ID: "run", Name: "Bash", Args: json.RawMessage(`{"command":"sleep 30"}`)},
				fake.ToolCall{ID: "queued", Name: "Bash", Args: json.RawMessage(`{"command":"touch queued.txt"}`)},
			), text("went on")}},
			{Name: "stop", Match: "^stop it$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "s1", Name: "TaskStop",
				Args: json.RawMessage(`{"task_id":"` + childID + `"}`)}), text("stopped it")}},
			{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}},
		}})
	}
	script("")
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "bg"), "COMPLETED")
	child := h.children(sid)[0]
	results := func() map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, it := range h.items(child) {
			if it.Type != conversation.ToolResult {
				continue
			}
			var c map[string]any
			if json.Unmarshal(it.Content, &c) == nil {
				id, _ := c["call_id"].(string)
				out[id] = c
			}
		}
		return out
	}
	h.eventually("the child's command runs", func() bool {
		for _, it := range h.items(child) {
			if it.Type == conversation.ToolCall && strings.Contains(string(it.Content), `"run"`) {
				return true
			}
		}
		return false
	})
	time.Sleep(300 * time.Millisecond)
	script(child)
	h.waitTurn(sid, h.submit(sid, "stop it"), "COMPLETED")
	if got := lastToolResult(h.req("stop", 1)); !strings.HasPrefix(got, `{"message":"Successfully stopped task: `+child+" (") || !strings.Contains(got, `","task_id":"`+child+`","task_type":"local_agent","command":"`) {
		t.Fatalf("TaskStop result %q", got)
	}
	h.eventually("the child's calls are recorded", func() bool { return len(results()) == 2 })
	got := results()
	if got["run"]["output"] != agent.TaskStoppedRunningText || got["run"]["is_error"] != true || got["run"]["interrupted"] != true {
		t.Fatalf("the call that was running: %v", got["run"])
	}
	if got["queued"]["output"] != agent.TaskStoppedSkippedText || got["queued"]["is_error"] != true {
		t.Fatalf("the queued call: %v", got["queued"])
	}
	for id, r := range got {
		if out, _ := r["output"].(string); strings.Contains(out, "The user doesn't want") || out == tools.UserRejected {
			t.Fatalf("call %s was recorded as refused by the user: %q", id, out)
		}
	}
	// Claude's stop, not a person's: the run says so, and an agent's
	// message reaches the child without an explicit wake.
	h.eventually("cancelled run", func() bool {
		c := h.events(sid, "subagent.completed")
		return len(c) == 1 && payload(c[0])["status"] == "cancelled"
	})
	if m, err := h.c.SessionMessages(h.ctx, child, client.MessagesOptions{}); err != nil || m.AgentMessagesRefused {
		t.Fatalf("a subagent Claude stopped refuses agents' messages: %v %+v", err, m)
	}
	res, err := h.c.SendMessage(h.ctx, child, "keep going", client.SendMessageOptions{FromSessionID: sid})
	if err != nil {
		t.Fatalf("message to the stopped subagent: %v %+v", err, res)
	}
}

// D352-29 (Claude Code 2.1.352; live 2.1.353, captures
// cc-2.1.353/tool-call-markers p14): the command a subagent started in
// the background ends when Claude stops the subagent.
func TestTaskStopEndsTheSubagentsBackgroundCommands(t *testing.T) {
	h := start(t)
	script := func(childID string) {
		h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
			{Name: "parent", Match: "^bg$", Steps: []fake.ScriptStep{calls(taskCall("c1", "worker", "WORK", true)), text("ok")}},
			{Name: "child", Match: "^WORK$", Steps: []fake.ScriptStep{
				calls(fake.ToolCall{ID: "back", Name: "Bash", Args: json.RawMessage(`{"command":"sleep 300","run_in_background":true}`)}),
				calls(fake.ToolCall{ID: "run", Name: "Bash", Args: json.RawMessage(`{"command":"sleep 30"}`)}),
				text("went on"),
			}},
			{Name: "stop", Match: "^stop it$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "s1", Name: "TaskStop",
				Args: json.RawMessage(`{"task_id":"` + childID + `"}`)}), text("stopped it")}},
			{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}},
		}})
	}
	script("")
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "bg"), "COMPLETED")
	child := h.children(sid)[0]
	running := func() int {
		ps, err := h.c.ProcessList(h.ctx, client.ProcessListOptions{SessionID: child})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, p := range ps {
			if p.Status == "running" {
				n++
			}
		}
		return n
	}
	h.eventually("the child's foreground command runs beside its background one", func() bool {
		for _, it := range h.items(child) {
			if it.Type == conversation.ToolCall && strings.Contains(string(it.Content), `"run"`) {
				return running() >= 1
			}
		}
		return false
	})
	time.Sleep(300 * time.Millisecond)
	script(child)
	h.waitTurn(sid, h.submit(sid, "stop it"), "COMPLETED")
	h.eventually("the child's commands have ended", func() bool { return running() == 0 })
}
