package openai

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// TOOL-21: a tool message holds text only, so the images and documents
// of the results follow, after all the results, in one user message.
func TestToolResultMediaFollowInUserMessage(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", &got)
	req := providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "look"}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
			providers.ToolUseBlock{CallID: "c1", Name: "read_file", Input: json.RawMessage(`{}`)},
			providers.ToolUseBlock{CallID: "c2", Name: "read_file", Input: json.RawMessage(`{}`)},
		}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: "c1", Content: "Read image (3 bytes)", Parts: []providers.ResultPart{
				{Type: "image", MediaType: "image/png", Data: "AAAA"},
				{Type: "document", MediaType: "application/pdf", Data: "BBBB"},
			}},
			providers.ToolResultBlock{CallID: "c2", Content: "1\tx"},
		}},
	}}
	runStream(t, srv, req)
	raw, _ := json.Marshal(got["messages"].([]any)[2:])
	want := `[{"content":"Read image (3 bytes)","role":"tool","tool_call_id":"c1"},{"content":"1\tx","role":"tool","tool_call_id":"c2"},{"content":[{"text":"Content of the tool result c1:","type":"text"},{"image_url":{"url":"data:image/png;base64,AAAA"},"type":"image_url"},{"file":{"file_data":"data:application/pdf;base64,BBBB","filename":"document-1.pdf"},"type":"file"}],"role":"user"}]`
	if string(raw) != want {
		t.Fatalf("messages:\n%s\nwant\n%s", raw, want)
	}
}
