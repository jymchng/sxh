package tools

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// OUT-12: Claude Code's InputValidationError texts (bundle bW, Cui).
func TestCheckInputGolden(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"file_path":{"type":"string"},"content":{"type":"string"},"limit":{"type":"integer"},"replace_all":{"type":"boolean"}},"required":["file_path","content"],"additionalProperties":false}`)
	cases := []struct{ in, want string }{
		{`{"file_path":"a","content":"b"}`, ""},
		{`{}`, "InputValidationError: Write failed due to the following issues:\nThe required parameter `file_path` is missing\nThe required parameter `content` is missing"},
		{`{"content":"b"}`, "InputValidationError: Write failed due to the following issue:\nThe required parameter `file_path` is missing"},
		{`{"file_path":"a","content":"b","extra":1}`, "InputValidationError: Write failed due to the following issue:\nAn unexpected parameter `extra` was provided"},
		{`{"file_path":1,"content":"b"}`, "InputValidationError: Write failed due to the following issue:\nThe parameter `file_path` type is expected as `string` but provided as `number`"},
		{`{"file_path":"a","content":"b","limit":"5","replace_all":"true"}`, ""},
		{`{"file_path":"a","content":"b","limit":1.5}`, "InputValidationError: Write failed due to the following issue:\nThe parameter `limit` type is expected as `integer` but provided as `number`"},
		// Claude Code 2.1.341 (live): a non-number for an integer.
		{`{"file_path":"a","content":"b","limit":"x"}`, "InputValidationError: Write failed due to the following issue:\nThe parameter `limit` type is expected as `number` but provided as `string`"},
		// sxh's older spelling.
		{`{"path":"a","content":"b"}`, ""},
	}
	for _, c := range cases {
		if got := CheckInputStrict("Write", schema, json.RawMessage(c.in)); got != c.want {
			t.Errorf("CheckInput(%s) =\n%s\nwant\n%s", c.in, got, c.want)
		}
	}
	if got := CheckInput("Write", schema, json.RawMessage(`{"file_path":"a","content":"b","extra":1}`)); got != "" {
		t.Errorf("non-strict check refused an extra parameter: %q", got)
	}
	monitor := json.RawMessage(`{"type":"object","properties":{"description":{"type":"string"},"timeout_ms":{"type":"number","default":300000}},"required":["description","timeout_ms"]}`)
	if got := CheckInput("Monitor", monitor, json.RawMessage(`{"description":"x"}`)); got != "" {
		t.Errorf("a required property with a default was refused: %q", got)
	}
	want := "InputValidationError: Write was called with input that could not be parsed as JSON.\nCommon causes: unescaped backslashes in file paths (use / or \\\\), unescaped control characters, or truncated output. Retry with valid JSON."
	if got := CheckInput("Write", schema, providers.UnparsedInput(`{"file_path":"a","content":"cut`)); got != want {
		t.Errorf("unparsed = %q", got)
	}
}
