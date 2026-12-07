package agents_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// AGENT-02 (Claude Code parity): a task call without run_in_background
// runs in the background. The parent turn ends right after the launch,
// subagent.started says background, the tool description says so, and
// the child's completion starts the notification turn.
func TestTaskRunsInTheBackgroundByDefault(t *testing.T) {
	h := start(t)
	args, _ := json.Marshal(map[string]any{"description": "default job", "prompt": "DEFAULTCHILD go"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "c1", Name: "Agent", Args: args}), text("launched"),
		}},
		{Name: "child", Match: "^DEFAULTCHILD", Steps: []fake.ScriptStep{{Text: []string{"child report"}, Hold: "default-child"}}},
		{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "launch")
	h.waitTurn(sid, tid, "COMPLETED") // while the child is held
	reqs := h.d.Fake().RequestsFor("parent")
	var desc string
	for _, tl := range reqs[0].Tools {
		if tl.Name == "Agent" {
			desc = tl.Description + string(tl.InputSchema)
		}
	}
	if !strings.Contains(desc, "Subagents run in the background by default; you'll be notified when one completes.") ||
		!strings.Contains(desc, "Agents run in the background by default") {
		t.Fatalf("task tool description:\n%s", desc)
	}
	if got := toolResultText(reqs[1].Messages[len(reqs[1].Messages)-1]); !strings.Contains(got, "in the background") {
		t.Fatalf("default call was not backgrounded: %q", got)
	}
	started := h.events(sid, "subagent.started")
	if len(started) != 1 || payload(started[0])["background"] != true {
		t.Fatalf("subagent.started %v", started)
	}
	h.d.Fake().Release("default-child")
	h.eventually("notification turn", func() bool { return len(h.d.Fake().RequestsFor("notice")) == 1 })
}

// agents.disable_background_tasks (SXH_DISABLE_BACKGROUND_TASKS, Claude
// Code CLAUDE_CODE_DISABLE_BACKGROUND_TASKS): only synchronous subagents;
// even run_in_background: true waits for the report.
func TestDisableBackgroundTasksRunsSubagentsInTheForeground(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.DisableBackgroundTasks = true })
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "sync job", "SYNCCHILD go", true)), text("done"),
		}},
		{Name: "child", Match: "^SYNCCHILD", Steps: []fake.ScriptStep{text("sync report")}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	reqs := h.d.Fake().RequestsFor("parent")
	for _, tl := range reqs[0].Tools {
		if tl.Name == "Agent" && !strings.Contains(tl.Description, "only synchronous subagents") {
			t.Fatalf("description with background disabled:\n%s", tl.Description)
		}
	}
	if got := toolResultText(reqs[1].Messages[len(reqs[1].Messages)-1]); !strings.Contains(got, "sync report") {
		t.Fatalf("the call did not wait for the report: %q", got)
	}
	if started := h.events(sid, "subagent.started"); len(started) != 1 || payload(started[0])["background"] != false {
		t.Fatalf("subagent.started %v", started)
	}
}
