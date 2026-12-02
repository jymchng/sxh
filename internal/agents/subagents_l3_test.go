package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// A foreground task: the parent's tool call waits for the child turn and
// returns its final text; subagent.started/completed are in the parent
// log; the child is a kind=subagent session with lineage.
func TestForegroundSubagentReturnsResult(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "find the answer", "CHILD find the answer", false)),
			text("parent saw the result"),
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{
			{Text: []string{"the answer is 42"}, Usage: &fake.UsageSpec{Input: 10, Output: 5}},
		}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "delegate")
	h.waitTurn(sid, tid, "COMPLETED")

	kids := h.children(sid)
	if len(kids) != 1 {
		t.Fatalf("children = %v", kids)
	}
	child := kids[0]
	started := h.events(sid, "subagent.started")
	completed := h.events(sid, "subagent.completed")
	if len(started) != 1 || len(completed) != 1 {
		t.Fatalf("started=%d completed=%d", len(started), len(completed))
	}
	cp := payload(completed[0])
	if cp["child_session_id"] != child || cp["status"] != "completed" || cp["result_preview"] != "the answer is 42" {
		t.Fatalf("completed payload %v", cp)
	}
	if u, ok := cp["usage"].(map[string]any); !ok || u["input_tokens"].(float64) != 10 {
		t.Fatalf("usage %v", cp["usage"])
	}
	// The parent's second model call saw the child's text in the tool result.
	reqs := h.d.Fake().RequestsFor("parent")
	if len(reqs) != 2 {
		t.Fatalf("parent requests = %d", len(reqs))
	}
	last := reqs[1].Messages[len(reqs[1].Messages)-1]
	if !strings.Contains(last.Text()+toolResultText(last), "the answer is 42") {
		t.Fatalf("tool result not seen by the parent: %+v", last)
	}
}
