package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// TOOL-85: a tool result without text is never sent empty. The API
// rejects an empty error result ("content cannot be empty if `is_error`
// is true"), which failed every later request of the session; the texts
// are Claude Code 2.1.337's.
func TestEmptyToolResultIsNeverSentEmpty(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, okSSE, &got)
	req := providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
			providers.ToolUseBlock{CallID: "c1", Name: "execute_shell", Input: json.RawMessage(`{"command":"pkill -f x"}`)},
			providers.ToolUseBlock{CallID: "c2", Name: "mcp__srv__do", Input: json.RawMessage(`{}`)},
			providers.ToolUseBlock{CallID: "c3", Name: "execute_shell", Input: json.RawMessage(`{"command":"true"}`)},
			providers.ToolUseBlock{CallID: "c4", Name: "execute_shell", Input: json.RawMessage(`{"command":"exit 3"}`)},
			providers.ToolUseBlock{CallID: "c5", Name: "read_file", Input: json.RawMessage(`{"path":"a.png"}`)},
		}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: "c1", IsError: true},
			providers.ToolResultBlock{CallID: "c2", Content: " \n", IsError: true},
			providers.ToolResultBlock{CallID: "c3"},
			providers.ToolResultBlock{CallID: "c4", Content: "Exit code 3", IsError: true},
			providers.ToolResultBlock{CallID: "c5", IsError: true, Parts: []providers.ResultPart{
				{Type: "text", Text: " "},
				{Type: "image", MediaType: "image/png", Data: "AAAA"},
			}},
		}},
	}}
	runStream(t, srv, req)
	results := got["messages"].([]any)[2].(map[string]any)["content"].([]any)
	raw, _ := json.Marshal(results)
	want := `[{"content":"Command failed with no output","is_error":true,"tool_use_id":"c1","type":"tool_result"},` +
		`{"content":"Command failed with no output","is_error":true,"tool_use_id":"c2","type":"tool_result"},` +
		`{"content":"(execute_shell completed with no output)","tool_use_id":"c3","type":"tool_result"},` +
		`{"content":"Exit code 3","is_error":true,"tool_use_id":"c4","type":"tool_result"},` +
		`{"content":[{"source":{"data":"AAAA","media_type":"image/png","type":"base64"},"type":"image"}],"is_error":true,"tool_use_id":"c5","type":"tool_result"}]`
	if string(raw) != want {
		t.Fatalf("results:\n%s\nwant\n%s", raw, want)
	}
	for _, r := range results {
		m := r.(map[string]any)
		if c, ok := m["content"]; !ok || c == "" || c == nil {
			t.Fatalf("empty tool_result sent: %v", m)
		}
	}
}

// A result whose call is not in the request (cut by a history view)
// still gets a text.
func TestEmptyToolResultWithoutItsCall(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, okSSE, &got)
	runStream(t, srv, providers.Request{Messages: []providers.Message{
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: "c1"},
			providers.ToolResultBlock{CallID: "c2", IsError: true},
		}},
	}})
	raw, _ := json.Marshal(got["messages"].([]any)[0].(map[string]any)["content"])
	want := `[{"content":"(Tool completed with no output)","tool_use_id":"c1","type":"tool_result"},{"content":"Command failed with no output","is_error":true,"tool_use_id":"c2","type":"tool_result"}]`
	if string(raw) != want {
		t.Fatalf("results:\n%s\nwant\n%s", raw, want)
	}
}
