package openai

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// TOOL-85: a tool result without text is never sent empty; the texts are
// Claude Code 2.1.337's. A tool message has no error flag, so the text
// alone tells the model that the call failed.
func TestEmptyToolResultIsNeverSentEmpty(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", &got)
	req := providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
			providers.ToolUseBlock{CallID: "c1", Name: "execute_shell", Input: json.RawMessage(`{"command":"pkill -f x"}`)},
			providers.ToolUseBlock{CallID: "c2", Name: "mcp__srv__do", Input: json.RawMessage(`{}`)},
			providers.ToolUseBlock{CallID: "c3", Name: "execute_shell", Input: json.RawMessage(`{"command":"true"}`)},
			providers.ToolUseBlock{CallID: "c4", Name: "execute_shell", Input: json.RawMessage(`{"command":"exit 3"}`)},
		}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: "c1", IsError: true},
			providers.ToolResultBlock{CallID: "c2", Content: " \n", IsError: true},
			providers.ToolResultBlock{CallID: "c3"},
			providers.ToolResultBlock{CallID: "c4", Content: "Exit code 3", IsError: true},
		}},
	}}
	runStream(t, srv, req)
	raw, _ := json.Marshal(got["messages"].([]any)[2:])
	want := `[{"content":"Command failed with no output","role":"tool","tool_call_id":"c1"},` +
		`{"content":"Command failed with no output","role":"tool","tool_call_id":"c2"},` +
		`{"content":"(execute_shell completed with no output)","role":"tool","tool_call_id":"c3"},` +
		`{"content":"Exit code 3","role":"tool","tool_call_id":"c4"}]`
	if string(raw) != want {
		t.Fatalf("messages:\n%s\nwant\n%s", raw, want)
	}
}
