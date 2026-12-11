package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// The texts Claude Code 2.1.341 gave live for each shape
// (captures/cc-2.1.341/slash-mz/cc-bad-<mode>-log.jsonl).
func TestToolsIssuesAsClaudeCode(t *testing.T) {
	ok := `{"name":"a","inputSchema":{"type":"object"}}`
	for _, tc := range []struct{ tool, want string }{
		{`{"name":"x","inputSchema":{"type":"object","properties":{},"required":null}}`, "tools.1.inputSchema.required: Invalid input: expected array, received null"},
		{`{"name":"x","inputSchema":{"type":"object","properties":{},"required":"x"}}`, "tools.1.inputSchema.required: Invalid input: expected array, received string"},
		{`{"name":"x","inputSchema":{"type":"object","properties":{},"required":[1]}}`, "tools.1.inputSchema.required.0: Invalid input: expected string, received number"},
		{`{"name":"x","inputSchema":{"properties":{}}}`, `tools.1.inputSchema.type: Invalid input: expected "object"`},
		{`{"name":"x","inputSchema":{"type":"array"}}`, `tools.1.inputSchema.type: Invalid input: expected "object"`},
		{`{"name":"x","inputSchema":{"type":"object","properties":null}}`, "tools.1.inputSchema.properties: Invalid input: expected record, received null"},
		{`{"name":"x","inputSchema":{"type":"object","properties":[]}}`, "tools.1.inputSchema.properties: Invalid input: expected record, received array"},
		{`{"name":"x","inputSchema":null}`, "tools.1.inputSchema: Invalid input: expected object, received null"},
		{`{"name":"x","inputSchema":"object"}`, "tools.1.inputSchema: Invalid input: expected object, received string"},
		{`{"name":"x"}`, "tools.1.inputSchema: Invalid input: expected object, received undefined"},
		{`{"inputSchema":{"type":"object"}}`, "tools.1.name: Invalid input: expected string, received undefined"},
		{`{"name":"x","inputSchema":{"type":"object","properties":null,"required":null}}`, "tools.1.inputSchema.properties: Invalid input: expected record, received null, tools.1.inputSchema.required: Invalid input: expected array, received null"},
		// Taken as they are.
		{`{"name":"x","inputSchema":{"type":"object","properties":{"x":"string"}}}`, ""},
		{`{"name":"x","inputSchema":{"type":"object","anyOf":[{}]},"outputSchema":{"type":"array"}}`, ""},
	} {
		var res map[string]json.RawMessage
		if err := json.Unmarshal([]byte(`{"tools":[`+ok+`,`+tc.tool+`]}`), &res); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(toolsIssues(res), ", "); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.tool, got, tc.want)
		}
	}
	if got := (&InvalidResultError{Method: "tools/list", Issues: toolsIssues(map[string]json.RawMessage{})}).Error(); got != "Invalid result for tools/list: tools: Invalid input: expected array, received undefined" {
		t.Errorf("no tools: %q", got)
	}
}
