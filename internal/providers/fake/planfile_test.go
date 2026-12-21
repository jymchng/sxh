package fake

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// {{plan_file}} in a scripted tool call's arguments is the plan file
// that plan mode's reminder names in the request.
func TestScriptPlanFileTemplate(t *testing.T) {
	req := providers.Request{Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
		providers.TextBlock{Text: "No plan file exists yet. You should create your plan at /home/u/.sxh/plans/calm-otter.md using the Write tool."},
	}}}}
	calls := []ToolCall{
		{ID: "w", Name: "Write", Args: json.RawMessage(`{"path": "{{plan_file}}", "content": "# Plan"}`)},
		{ID: "x", Name: "ExitPlanMode", Args: json.RawMessage(`{}`)},
	}
	got := withPlanFile(calls, req)
	if string(got[0].Args) != `{"path": "/home/u/.sxh/plans/calm-otter.md", "content": "# Plan"}` || string(got[1].Args) != `{}` {
		t.Fatalf("%s %s", got[0].Args, got[1].Args)
	}
	if string(calls[0].Args) != `{"path": "{{plan_file}}", "content": "# Plan"}` {
		t.Fatal("the script's own calls changed")
	}
	plain := []ToolCall{{ID: "a", Name: "Bash", Args: json.RawMessage(`{"command":"ls"}`)}}
	if got := withPlanFile(plain, req); &got[0] != &plain[0] {
		t.Fatal("calls without the template were copied")
	}
}
