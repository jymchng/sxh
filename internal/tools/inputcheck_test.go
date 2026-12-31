package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// The older names TaskStop and ScheduleWakeup take are no unexpected
// parameters; others are.
func TestOlderParamsPass(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"task_id":{"type":"string"}},"additionalProperties":false}`)
	if got := CheckInput("TaskStop", schema, json.RawMessage(`{"process_id":"prc_1"}`)); got != "" {
		t.Errorf("process_id: %s", got)
	}
	if got := CheckInput("TaskStop", schema, json.RawMessage(`{"foo":1}`)); !strings.Contains(got, "unexpected parameter `foo`") {
		t.Errorf("foo: %q", got)
	}
}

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
	if got := CheckInput("Monitor", monitor, json.RawMessage(`{"description":"x","command":"true"}`)); got != "" {
		t.Errorf("a required property with a default was refused: %q", got)
	}
	const oneOf = "InputValidationError: [\n  {\n    \"code\": \"custom\",\n    \"path\": [],\n    \"message\": \"exactly one of command or ws\"\n  }\n]"
	if got := CheckInput("Monitor", monitor, json.RawMessage(`{"description":"x"}`)); got != oneOf {
		t.Errorf("a monitor of nothing: %q", got)
	}
	bash := json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"},"timeout":{"type":"number"}},"required":["command"],"additionalProperties":false}`)
	for in, want := range map[string]string{
		`"x"`: "InputValidationError: Bash failed due to the following issues:\nThe required parameter `command` is missing\nAn unexpected parameter `0` was provided",
		`{"command":"true","run_in_background":"yes"}`:  "InputValidationError: Bash failed due to the following issue:\nThe parameter `run_in_background` type is expected as `boolean` but provided as `string`",
		`{"command":"true","run_in_background":"true"}`: "",
	} {
		if got := CheckInput("Bash", bash, json.RawMessage(in)); got != want {
			t.Errorf("CheckInput(Bash, %s) =\n%s\nwant\n%s", in, got, want)
		}
	}
	// What the conversation keeps of an input with strings for numbers.
	read := json.RawMessage(`{"type":"object","properties":{"file_path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"}},"required":["file_path"],"additionalProperties":false}`)
	for _, c := range []struct{ tool, in, want string }{
		{"Bash", `{"command":"true","timeout":"5000"}`, `{"command":"true","timeout":5000}`},
		{"Bash", `{"command":"true","run_in_background":"false"}`, `{"command":"true","run_in_background":false}`},
		{"Bash", `{"command":"true","timeout":"5000","foo":1}`, `{"command":"true","timeout":"5000","foo":1}`},
		{"Read", `{"file_path":"a","offset":"-1"}`, `{"file_path":"a","offset":-1}`},
		{"Read", `{"file_path":"a","limit":"1"}`, `{"file_path":"a","limit":"1"}`},
	} {
		schema := bash
		if c.tool == "Read" {
			schema = read
		}
		if got := string(ReplayedInput(c.tool, schema, json.RawMessage(c.in))); got != c.want {
			t.Errorf("ReplayedInput(%s, %s) = %s, want %s", c.tool, c.in, got, c.want)
		}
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

// Claude Code 2.1.358 (live, scripts/parity/gen-oddctl.py) refuses a Bash
// command with a control character other than tab and newline, and takes
// format characters; WebFetch takes an address with one.
func TestCheckInputControlCharacters(t *testing.T) {
	schema := json.RawMessage(`{"properties":{"command":{"type":"string"},"description":{"type":"string"},"url":{"type":"string","format":"uri"}}}`)
	check := func(tool, key, v string) string {
		in, _ := json.Marshal(map[string]string{key: v})
		return CheckInput(tool, schema, in)
	}
	const want = "InputValidationError: [\n  {\n    \"code\": \"custom\",\n    \"path\": [\n      \"command\"\n    ],\n    \"message\": \"command contains control characters that would be hidden in the approval dialog\"\n  }\n]"
	for r := rune(0); r < 0xa1; r++ {
		refused := r < 0x20 && r != '\t' && r != '\n' || r >= 0x7f && r <= 0x9f
		if got := check("Bash", "command", "echo 'a"+string(r)+"b'"); (got == want) != refused || !refused && got != "" {
			t.Errorf("%U: %q", r, got)
		}
	}
	for _, r := range []rune{0xad, 0x200b, 0x200e, 0x202e, 0x2028, 0x2066, 0xfeff, 0xe0041} {
		if got := check("Bash", "command", "echo "+string(r)); got != "" {
			t.Errorf("%U: %q", r, got)
		}
	}
	if got := check("Bash", "description", "a\x1b[31mb"); got != "" {
		t.Errorf("description: %q", got)
	}
	if got := check("WebFetch", "url", " http://127.0.0.1:9/\x1bx\n"); got != "" {
		t.Errorf("url: %q", got)
	}
}

func TestCoerceInput(t *testing.T) {
	schema := json.RawMessage(`{"properties":{"b":{"type":"boolean"},"n":{"type":"number"},"i":{"type":"integer"},"s":{"type":"string"}}}`)
	for in, want := range map[string]string{
		`{"b":"true","n":" 5 ","i":"-1","s":"7"}`: `{"b":true,"i":-1,"n":5,"s":"7"}`,
		`{"b":"True"}`: `{"b":"True"}`, `{"b":"yes"}`: `{"b":"yes"}`, `{"n":"1e3"}`: `{"n":"1e3"}`, `{"i":"1.5"}`: `{"i":"1.5"}`, `{"n":""}`: `{"n":""}`, `"x"`: `"x"`,
	} {
		if got := string(CoerceInput("Bash", schema, json.RawMessage(in))); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// Workflow's args written as text: an object or a list becomes the value,
// other text stays text (2.1.354, live, zwg).
func TestCoerceWorkflowArgs(t *testing.T) {
	for in, want := range map[string]string{
		`"[1,2]"`: `[1,2]`, `" {\"a\":1} "`: `{"a":1}`, `"[]"`: `[]`,
		`"5"`: `"5"`, `"true"`: `"true"`, `"null"`: `"null"`, `"{bad"`: `"{bad"`, `""`: `""`, `5`: `5`,
	} {
		in, want = `{"args":`+in+`}`, `{"args":`+want+`}`
		if got := string(CoerceInput("Workflow", json.RawMessage(`{"properties":{"args":{}}}`), json.RawMessage(in))); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// HEAD-44: the validator's own list of issues beside the sentences, as
// Claude Code 2.1.358's stream-json writes it in tool_use_result (live,
// parity runs oddread, oddbash and oddsearch): parameters in the
// schema's order, then the unknown keys in the input's order.
func TestCheckInputIssues(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"file_path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"},"flag":{"type":"boolean"}},"required":["file_path"],"additionalProperties":false}`)
	issue := func(body string) string { return "InputValidationError: [\n  {\n" + body + "\n  }\n]" }
	cases := []struct{ name, in, want string }{
		{"fits", `{"file_path":"a"}`, ""},
		{"missing", `{}`, issue("    \"expected\": \"string\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"file_path\"\n    ],\n    \"message\": \"Invalid input: expected string, received undefined\"")},
		{"type", `{"file_path":1}`, issue("    \"expected\": \"string\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"file_path\"\n    ],\n    \"message\": \"Invalid input: expected string, received number\"")},
		{"not whole", `{"file_path":"a","offset":1.5}`, issue("    \"expected\": \"int\",\n    \"format\": \"safeint\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"offset\"\n    ],\n    \"message\": \"Invalid input: expected int, received number\"")},
		{"no number", `{"file_path":"a","limit":"x"}`, issue("    \"expected\": \"number\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"limit\"\n    ],\n    \"message\": \"Invalid input: expected number, received string\"")},
		{"null", `{"file_path":"a","offset":null}`, issue("    \"expected\": \"number\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"offset\"\n    ],\n    \"message\": \"Invalid input: expected number, received null\"")},
		{"unknown key", `{"file_path":"a","bogus":1}`, issue("    \"code\": \"unrecognized_keys\",\n    \"keys\": [\n      \"bogus\"\n    ],\n    \"path\": [],\n    \"message\": \"Unrecognized key: \\\"bogus\\\"\"")},
		{"unknown keys", `{"zz":1,"file_path":"a","aa":1}`, issue("    \"code\": \"unrecognized_keys\",\n    \"keys\": [\n      \"zz\",\n      \"aa\"\n    ],\n    \"path\": [],\n    \"message\": \"Unrecognized keys: \\\"zz\\\", \\\"aa\\\"\"")},
	}
	for _, c := range cases {
		text, got := CheckInputIssues("Read", schema, json.RawMessage(c.in))
		if got != c.want {
			t.Errorf("%s: issues\n got %s\nwant %s", c.name, got, c.want)
		}
		if (text == "") != (c.want == "") || text != CheckInput("Read", schema, json.RawMessage(c.in)) {
			t.Errorf("%s: text %q", c.name, text)
		}
	}
	// Several: the schema's order, whatever the input's, then the keys.
	_, got := CheckInputIssues("Read", schema, json.RawMessage(`{"x":1,"flag":3,"limit":[]}`))
	var list []struct {
		Code string   `json:"code"`
		Path []string `json:"path"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(got, "InputValidationError: ")), &list); err != nil || len(list) != 4 {
		t.Fatalf("list: %v\n%s", err, got)
	}
	for i, want := range []string{"file_path", "limit", "flag", ""} {
		if p := strings.Join(list[i].Path, "."); p != want {
			t.Errorf("issue %d: path %q, want %q\n%s", i, p, want, got)
		}
	}
	if list[3].Code != "unrecognized_keys" {
		t.Errorf("last issue: %s", list[3].Code)
	}
	// An input that is no object has no list here.
	if text, got := CheckInputIssues("Read", schema, json.RawMessage(`"abc"`)); text == "" || got != "" {
		t.Errorf("string input: %q, %q", text, got)
	}
}
