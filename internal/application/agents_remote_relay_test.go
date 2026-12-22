package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// REMOTE-15, REMOTE-18: which remote prompts are relayed (Claude Code's
// fallback reasons), the relayed call id and what a refusal tells the
// remote daemon.
func TestRemoteRelayRules(t *testing.T) {
	var write tools.Tool = stubTool{}
	obj := json.RawMessage(`{"file_path":"a","content":"b"}`)
	for _, c := range []struct {
		p    remotePrompt
		name string
		want string
	}{
		{remotePrompt{ID: "a", Input: obj}, "Write", ""},
		{remotePrompt{Input: obj}, "Write", "no_request_id"},
		{remotePrompt{ID: "a", Input: obj, Escalated: true}, "Write", "escalated_ask"},
		{remotePrompt{ID: "a", Input: json.RawMessage(`[1]`)}, "Write", "invalid_input"},
		{remotePrompt{ID: "a", Input: obj}, "mcp__srv__tool", "mcp_tool"},
		{remotePrompt{ID: "a", Input: obj}, builtin.SkillToolName, "skill_tool"},
		{remotePrompt{ID: "a", Input: obj}, "ExitPlanMode", "plan_mode_tool"},
	} {
		if got := relayRefusal(c.p, write, c.name); got != c.want {
			t.Errorf("%s %+v: %q, want %q", c.name, c.p, got, c.want)
		}
	}
	if got := relayRefusal(remotePrompt{ID: "a", Input: obj}, stubTool{waits: true}, "AskUserQuestion"); got != "requires_user_interaction" {
		t.Errorf("a question: %q", got)
	}
	if got := relayRefusal(remotePrompt{ID: "a", Input: obj}, nil, "Nope"); got != "unknown_tool" {
		t.Errorf("unknown tool: %q", got)
	}
	if id := remoteRelayCallID("ses_1", "call_1"); !strings.HasPrefix(id, "remote_") || len(id) != len("remote_")+32 {
		t.Errorf("call id %q", id)
	}
	for in, want := range map[string]string{
		permissions.SubagentDenied:                     "",
		permissions.SubagentDeclined:                   "",
		permissions.SubagentDeniedSaid + "not there":   "not there",
		"Permission to use Write has been denied.":     "Permission to use Write has been denied.",
		permissions.UserRejectedSaid + "use the other": "use the other",
	} {
		if got := relayNote(in); got != want {
			t.Errorf("relayNote(%q) = %q, want %q", in, got, want)
		}
	}
}

type stubTool struct{ waits bool }

func (stubTool) Definition() tools.Definition { return tools.Definition{Name: "Write"} }
func (stubTool) Execute(context.Context, json.RawMessage) (tools.Result, error) {
	return tools.Result{}, nil
}
func (s stubTool) WaitsForUser() bool { return s.waits }
