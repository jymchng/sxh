package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

const okSSE = `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":1,"output_tokens":1}}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`

// TOOL-21: a tool result with an image or a document is sent as content
// blocks; one without stays a string.
func TestToolResultMediaBlocks(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, okSSE, &got)
	req := providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "look"}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
			providers.ToolUseBlock{CallID: "c1", Name: "read_file", Input: json.RawMessage(`{"path":"a.png"}`)},
			providers.ToolUseBlock{CallID: "c2", Name: "read_file", Input: json.RawMessage(`{"path":"a.txt"}`)},
		}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: "c1", Content: "Read image (3 bytes)", Parts: []providers.ResultPart{
				{Type: "image", MediaType: "image/png", Data: "AAAA"},
				{Type: "text", Text: "[Image: note]"},
				{Type: "document", MediaType: "application/pdf", Data: "BBBB"},
			}},
			providers.ToolResultBlock{CallID: "c2", Content: "1\tx"},
		}},
	}}
	runStream(t, srv, req)
	msgs := got["messages"].([]any)
	results := msgs[2].(map[string]any)["content"].([]any)
	raw, _ := json.Marshal(results)
	// The last block of the last message ends a prompt cache breakpoint.
	want := `[{"content":[{"source":{"data":"AAAA","media_type":"image/png","type":"base64"},"type":"image"},{"text":"[Image: note]","type":"text"},{"source":{"data":"BBBB","media_type":"application/pdf","type":"base64"},"type":"document"}],"tool_use_id":"c1","type":"tool_result"},{"cache_control":{"type":"ephemeral"},"content":"1\tx","tool_use_id":"c2","type":"tool_result"}]`
	if string(raw) != want {
		t.Fatalf("results:\n%s\nwant\n%s", raw, want)
	}
}
