package anthropic

import (
	"encoding/json"
	"testing"
)

// Claude Code 2.1.341's tool_result key order (live, parity capture
// cc-2.1.341/tool-result-keys.txt): a failed call {type, content,
// is_error, tool_use_id}, a tool's own result {tool_use_id, type,
// content[, is_error]}, the cache breakpoint last.
func TestToolResultKeyOrder(t *testing.T) {
	for _, c := range []struct {
		b    block
		want string
	}{
		{block{Type: "tool_result", ToolUseID: "t1", Content: "ok"},
			`{"tool_use_id":"t1","type":"tool_result","content":"ok"}`},
		{block{Type: "tool_result", ToolUseID: "t1", Content: "2", ErrorSet: true, CacheControl: breakpoint("")},
			`{"tool_use_id":"t1","type":"tool_result","content":"2","is_error":false,"cache_control":{"type":"ephemeral"}}`},
		{block{Type: "tool_result", ToolUseID: "t1", Content: "Exit code 3", IsError: true, ErrorSet: true, CacheControl: breakpoint("")},
			`{"type":"tool_result","content":"Exit code 3","is_error":true,"tool_use_id":"t1","cache_control":{"type":"ephemeral"}}`},
		{block{Type: "tool_result", ToolUseID: "t1", Blocks: []block{{Type: "text", Text: "a"}}},
			`{"tool_use_id":"t1","type":"tool_result","content":[{"type":"text","text":"a"}]}`},
	} {
		got, err := json.Marshal(c.b)
		if err != nil || string(got) != c.want {
			t.Fatalf("got  %s\nwant %s (%v)", got, c.want, err)
		}
	}
}
