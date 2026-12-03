package agents_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// A child's tool calls are counted (AGENT-04, AGENT-09): in
// subagent.completed usage, in session.tree, and in the foreground
// result footer.
func TestChildToolCallsReported(t *testing.T) {
	h := start(t)
	ls, _ := json.Marshal(map[string]any{"path": "."})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^count$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "lister", "LISTER go", false)),
			text("done"),
		}},
		{Name: "child", Match: "^LISTER", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "l1", Name: "list_directory", Args: ls}, {ID: "l2", Name: "list_directory", Args: ls}},
				Usage: &fake.UsageSpec{Input: 10, Output: 5}},
			{Text: []string{"listed"}, Usage: &fake.UsageSpec{Input: 20, Output: 5}},
		}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "count"), "COMPLETED")
	cp := payload(h.events(sid, "subagent.completed")[0])
	if u, ok := cp["usage"].(map[string]any); !ok || u["tool_calls"].(float64) != 2 || u["model_calls"].(float64) != 2 {
		t.Fatalf("completed usage %v", cp["usage"])
	}
	root, err := h.c.SessionTree(h.ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if c := root.Children[0]; c.Usage == nil || c.Usage.ToolCalls != 2 || root.SubtreeUsage == nil || root.SubtreeUsage.ToolCalls != 2 {
		t.Fatalf("tree child usage %+v", c.Usage)
	}
	reqs := h.d.Fake().RequestsFor("parent")
	if got := toolResultText(reqs[1].Messages[len(reqs[1].Messages)-1]); !strings.Contains(got, "2 tool calls") {
		t.Fatalf("foreground footer %q", got)
	}
}
