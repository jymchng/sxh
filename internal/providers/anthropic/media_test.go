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
			providers.ToolUseBlock{CallID: "c1", Name: "Read", Input: json.RawMessage(`{"path":"a.png"}`)},
			providers.ToolUseBlock{CallID: "c2", Name: "Read", Input: json.RawMessage(`{"path":"a.txt"}`)},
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
	want := `[{"content":[{"source":{"data":"AAAA","media_type":"image/png","type":"base64"},"type":"image"},{"text":"[Image: note]","type":"text"},{"source":{"data":"BBBB","media_type":"application/pdf","type":"base64"},"type":"document"}],"tool_use_id":"c1","type":"tool_result"},{"content":"1\tx","tool_use_id":"c2","type":"tool_result"}]`
	if string(raw) != want {
		t.Fatalf("results:\n%s\nwant\n%s", raw, want)
	}
}

// HEAD-45: an MCP tool's failure with a picture is not marked as an
// error, and says that it failed in a block of its own (Claude Code
// 2.1.358, live, probe md of round 7).
func TestMCPFailureWithPicture(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, okSSE, &got)
	req := providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "look"}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
			providers.ToolUseBlock{CallID: "c1", Name: "mcp__odd__failimg", Input: json.RawMessage(`{}`)},
			providers.ToolUseBlock{CallID: "c2", Name: "mcp__odd__fail", Input: json.RawMessage(`{}`)},
		}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: "c1", Content: "bad", IsError: true, Parts: []providers.ResultPart{
				{Type: "text", Text: "bad"}, {Type: "image", MediaType: "image/png", Data: "AAAA"}, {Type: "text", Text: "[Image: source: /x.png]"},
			}},
			providers.ToolResultBlock{CallID: "c2", Content: "bad", IsError: true},
		}},
	}}
	runStream(t, srv, req)
	results := got["messages"].([]any)[2].(map[string]any)["content"].([]any)
	raw, _ := json.Marshal(results)
	want := `[{"content":[{"text":"This tool call failed.\n","type":"text"},{"text":"bad","type":"text"},{"source":{"data":"AAAA","media_type":"image/png","type":"base64"},"type":"image"},{"text":"[Image: source: /x.png]","type":"text"}],"is_error":false,"tool_use_id":"c1","type":"tool_result"},{"content":"bad","is_error":true,"tool_use_id":"c2","type":"tool_result"}]`
	if string(raw) != want {
		t.Fatalf("results:\n%s\nwant\n%s", raw, want)
	}
}

// COMP-10: an image of a user message (a pasted image) is an image
// block with a base64 source, after the prompt's text.
func TestUserImageBlock(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, okSSE, &got)
	req := providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
			providers.TextBlock{Text: "[Image #1] what is this?"},
			providers.ImageBlock{MediaType: "image/png", Data: "AAAA"},
		}},
	}}
	runStream(t, srv, req)
	msgs := got["messages"].([]any)
	content := msgs[len(msgs)-1].(map[string]any)["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("content: %v", content)
	}
	text, img := content[0].(map[string]any), content[1].(map[string]any)
	src, _ := img["source"].(map[string]any)
	if text["type"] != "text" || text["text"] != "[Image #1] what is this?" || img["type"] != "image" ||
		src["type"] != "base64" || src["media_type"] != "image/png" || src["data"] != "AAAA" {
		t.Fatalf("content: %v", content)
	}
}

// A picture that became a text (removed, damaged, a model without
// images) reaches the model as that text, not as "Read image (…)".
func TestToolResultPartsOfTextOnly(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, okSSE, &got)
	call := func(id string) providers.ContentBlock {
		return providers.ToolUseBlock{CallID: id, Name: "Read", Input: json.RawMessage(`{}`)}
	}
	runStream(t, srv, providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "look"}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{call("c1"), call("c2")}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: "c1", Content: "Read image (3 bytes)", Parts: []providers.ResultPart{{Type: "text", Text: "[Image removed]"}}},
			providers.ToolResultBlock{CallID: "c2", Content: "same", Parts: []providers.ResultPart{{Type: "text", Text: "same"}}},
		}},
	}})
	raw, _ := json.Marshal(got["messages"].([]any)[2].(map[string]any)["content"])
	if want := `[{"content":[{"text":"[Image removed]","type":"text"}],"tool_use_id":"c1","type":"tool_result"},{"content":"same","tool_use_id":"c2","type":"tool_result"}]`; string(raw) != want {
		t.Fatalf("results:\n%s\nwant\n%s", raw, want)
	}
}

// An MCP tool's result that worked is sent as its text blocks, one for
// each of the server's; a failed one and another tool's stay a string
// (Claude Code 2.1.358, live, capture cc-2.1.358/extensions-runtime,
// case mc1).
func TestMCPResultTextBlocks(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, okSSE, &got)
	call := func(id, name string) providers.ContentBlock {
		return providers.ToolUseBlock{CallID: id, Name: name, Input: json.RawMessage(`{}`)}
	}
	two := []providers.ResultPart{{Type: "text", Text: "first"}, {Type: "text", Text: "last"}}
	runStream(t, srv, providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{call("c1", "mcp__srv__mixed"), call("c2", "mcp__srv__fail"), call("c3", "Other")}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: "c1", Content: "first\nlast", Parts: two},
			providers.ToolResultBlock{CallID: "c2", Content: "first\nlast", Parts: two, IsError: true},
			providers.ToolResultBlock{CallID: "c3", Content: "first\nlast", Parts: two},
		}},
	}})
	raw, _ := json.Marshal(got["messages"].([]any)[2].(map[string]any)["content"])
	want := `[{"content":[{"text":"first","type":"text"},{"text":"last","type":"text"}],"tool_use_id":"c1","type":"tool_result"},` +
		`{"content":"first\nlast","is_error":true,"tool_use_id":"c2","type":"tool_result"},` +
		`{"content":"first\nlast","tool_use_id":"c3","type":"tool_result"}]`
	if string(raw) != want {
		t.Fatalf("results:\n%s\nwant\n%s", raw, want)
	}
}
