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
		{`{"file_path":"a","content":"b","limit":1.5}`, "InputValidationError: Write failed due to the following issue:\nThe parameter `limit` type is expected as `int` but provided as `number`"},
		// Claude Code 2.1.341 (live): a non-number for an integer.
		{`{"file_path":"a","content":"b","limit":"x"}`, "InputValidationError: Write failed due to the following issue:\nThe parameter `limit` type is expected as `number` but provided as `string`"},
		// sxh's older spelling.
		{`{"path":"a","content":"b"}`, ""},
	}
	for _, c := range cases {
		if got := CheckInput("Write", schema, json.RawMessage(c.in)); got != c.want {
			t.Errorf("CheckInput(%s) =\n%s\nwant\n%s", c.in, got, c.want)
		}
	}
	if got := CheckInput("Skill", schema, json.RawMessage(`{"file_path":"a","content":"b","extra":1}`)); got != "" {
		t.Errorf("a lenient tool refused an extra parameter: %q", got)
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

// Claude Code 2.1.354 (live, zextra and zstrict; capture
// docs/cc-parity/captures/cc-2.1.354/told).
func TestCheckInputValues(t *testing.T) {
	schema := json.RawMessage(`{"properties":{"url":{"type":"string","format":"uri"},"query":{"type":"string","minLength":2},"action":{"type":"string","enum":["keep","remove"]},"timeout_ms":{"type":"number","minimum":1000}},"additionalProperties":false}`)
	for _, c := range []struct{ tool, in, want string }{
		{"WebFetch", `{"url":"https://example.com/a"}`, ""},
		{"WebFetch", `{"url":"nope"}`, "InputValidationError: [\n  {\n    \"code\": \"invalid_format\",\n    \"format\": \"url\",\n    \"path\": [\n      \"url\"\n    ],\n    \"message\": \"Invalid URL\"\n  }\n]"},
		{"WebFetch", `{"url":"nope","foo":1}`, "InputValidationError: WebFetch failed due to the following issues:\nAn unexpected parameter `foo` was provided\nThe parameter `url` is invalid: Invalid URL"},
		{"WebSearch", `{"query":"x"}`, "InputValidationError: [\n  {\n    \"origin\": \"string\",\n    \"code\": \"too_small\",\n    \"minimum\": 2,\n    \"inclusive\": true,\n    \"path\": [\n      \"query\"\n    ],\n    \"message\": \"Too small: expected string to have >=2 characters\"\n  }\n]"},
		{"ExitWorktree", `{"action":"x","foo":1}`, "InputValidationError: ExitWorktree failed due to the following issues:\nAn unexpected parameter `foo` was provided\nThe parameter `action` is invalid: Invalid option: expected one of \"keep\"|\"remove\""},
		{"Bash", `{"timeout_ms":null}`, "InputValidationError: Bash failed due to the following issue:\nThe parameter `timeout_ms` type is expected as `number` but provided as `null`"},
		{"Bash", `{"timeout_ms":"1e3"}`, "InputValidationError: Bash failed due to the following issue:\nThe parameter `timeout_ms` type is expected as `number` but provided as `string`"},
	} {
		if got := CheckInput(c.tool, schema, json.RawMessage(c.in)); got != c.want {
			t.Errorf("%s %s:\n%s\nwant\n%s", c.tool, c.in, got, c.want)
		}
	}
}

func TestCoerceInput(t *testing.T) {
	schema := json.RawMessage(`{"properties":{"b":{"type":"boolean"},"n":{"type":"number"},"i":{"type":"integer"},"s":{"type":"string"}}}`)
	for in, want := range map[string]string{
		`{"b":"true","n":" 5 ","i":"-1","s":"7"}`: `{"b":true,"i":-1,"n":5,"s":"7"}`,
		`{"b":"True"}`: `{"b":"True"}`, `{"b":"yes"}`: `{"b":"yes"}`, `{"n":"1e3"}`: `{"n":"1e3"}`, `{"i":"1.5"}`: `{"i":"1.5"}`, `{"n":""}`: `{"n":""}`, `"x"`: `"x"`,
	} {
		if got := string(CoerceInput(schema, json.RawMessage(in))); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
