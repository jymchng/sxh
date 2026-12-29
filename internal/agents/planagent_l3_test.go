package agents_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// An agent whose file says `permissionMode: plan`, started from a
// session in the default mode: after its first tool results it is told
// that plan mode is active, and it is offered ExitPlanMode (Claude Code
// 2.1.358, live: auto-agent-special).
func TestPlanAgentIsToldPlanMode(t *testing.T) {
	h := start(t, allowTools)
	if err := os.MkdirAll(h.userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	def := "---\nname: zplan\ndescription: Plans.\npermissionMode: plan\n---\nPLAN PROMPT\n"
	if err := os.WriteFile(filepath.Join(h.userDir, "zplan.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(realPath(t, h.ws), "plan-out.txt")
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("a1", "Agent", map[string]any{"description": "plans", "prompt": "PLANKID write", "subagent_type": "zplan", "run_in_background": false})),
			text("done"),
		}},
		{Name: "child", Match: "PLANKID", Steps: []fake.ScriptStep{
			calls(toolCall("w1", "Write", map[string]any{"file_path": out, "content": "x\n"})),
			text("kid done"),
		}},
	}})
	sid := h.headlessSession("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	h.eventually("the agent's second request", func() bool { return len(h.d.Fake().RequestsFor("child")) >= 2 })
	reqs := h.d.Fake().RequestsFor("child")
	if strings.Contains(requestText(reqs[0]), "Plan mode is active.") {
		t.Error("the plan-mode text is in the agent's first request")
	}
	second := requestText(reqs[1])
	if !strings.Contains(second, "Plan mode is active. The user indicated that they do not want you to execute yet") {
		t.Errorf("the agent is not told that plan mode is active:\n%s", second)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("the agent wrote a file in plan mode")
	}
}
