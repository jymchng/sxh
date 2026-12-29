package agents_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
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

// An agent whose file says permissionMode: plan keeps ExitPlanMode in a
// print run, as in Claude Code 2.1.358 (live, auto-agent-special): the
// call is answered with the dialog's question as an error, since nobody
// can approve, and the agent stays in plan mode. A refused Write reads
// "Cannot write to <path> while in plan mode." sxh did not offer the
// tool there and answered "No such tool available".
func TestPlanAgentExitPlanModeInAPrintRun(t *testing.T) {
	// A print run denies instead of prompting (cmd/sxh launch flags).
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(`{"permissions":{"denyInsteadOfPrompting":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvUserFile, file)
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
			calls(toolCall("e1", "ExitPlanMode", map[string]any{})),
			calls(toolCall("w2", "Write", map[string]any{"file_path": out, "content": "x\n"})),
			text("kid done"),
		}},
	}})
	sid := h.headlessSession("p", "approver")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid, "mcp_non_interactive": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	h.eventually("the agent's last request", func() bool { return len(h.d.Fake().RequestsFor("child")) >= 4 })
	reqs := h.d.Fake().RequestsFor("child")
	var results []string
	for _, m := range reqs[3].Messages {
		for _, b := range m.Blocks {
			if tr, ok := b.(providers.ToolResultBlock); ok {
				results = append(results, tr.Content)
			}
		}
	}
	last := strings.Join(results, "\n")
	refused := "Cannot write to " + out + " while in plan mode."
	if n := strings.Count(last, refused); n != 2 {
		t.Errorf("%d refusals %q, want 2 (the second after ExitPlanMode):\n%s", n, refused, last)
	}
	if !strings.Contains(last, "Exit plan mode?") || strings.Contains(last, "No such tool available: ExitPlanMode") {
		t.Errorf("ExitPlanMode's answer:\n%s", last)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("the agent wrote a file in plan mode")
	}
	// The run itself, in plan mode or not, is still not offered the tool.
	for _, d := range h.d.Fake().RequestsFor("parent")[0].Tools {
		if d.Name == "ExitPlanMode" {
			t.Error("the print run is offered ExitPlanMode")
		}
	}
}
