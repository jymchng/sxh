package main

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// OWN-122: tool_result_meta of a failed call, as Claude Code 2.1.358
// writes it (live, parity runs oddread, oddedit, oddsearch, oddtools).
func TestErrorResultMeta(t *testing.T) {
	accept := map[string]any{"decision": "accept", "source": "config", "reason_type": "rule"}
	advice := map[string]any{"kind": "advice_to_claude"}
	rule := json.RawMessage(`{"allowed_by":"rule"}`)
	cases := []struct {
		tool, out string
		want      map[string]any
	}{
		{"Read", "<tool_use_error>InputValidationError: Read failed due to the following issue:\nThe required parameter `file_path` is missing</tool_use_error>",
			map[string]any{"input_invalid": true, "remedy": advice}},
		{"WebFetch", "<tool_use_error>InputValidationError: WebFetch failed due to the following issue:\nThe required parameter `prompt` is missing\n\nThis tool's schema was not sent to the API — it was not in the discovered-tool set</tool_use_error>",
			map[string]any{"remedy": advice}},
		{"Grep", "<tool_use_error>InputValidationError: [\n  {\n</tool_use_error>", map[string]any{"input_invalid": true}},
		{"Edit", "<tool_use_error>String to replace not found in file.\nString: x</tool_use_error>", map[string]any{"file_refusal": map[string]any{"reason": "text_not_found"}}},
		{"Edit", "<tool_use_error>Found 3 matches of the string to replace, but replace_all is false.</tool_use_error>", map[string]any{"file_refusal": map[string]any{"reason": "text_repeated", "matches": 3}}},
		{"Edit", "<tool_use_error>No changes to make: old_string and new_string are exactly the same.</tool_use_error>", map[string]any{"file_refusal": map[string]any{"reason": "no_change"}}},
		{"Edit", "<tool_use_error>File does not exist. Note: your current working directory is /w.</tool_use_error>", map[string]any{"file_refusal": map[string]any{"reason": "file_not_found"}}},
		{"NotebookEdit", "<tool_use_error>File has not been read yet. Read it first before writing to it.</tool_use_error>", map[string]any{"file_refusal": map[string]any{"reason": "not_read"}}},
		{"Read", "File does not exist. Note: your current working directory is /w.", map[string]any{"file_refusal": map[string]any{"reason": "file_not_found"}, "permission_decision": accept}},
		{"Read", "EISDIR: illegal operation on a directory, read '/w'", map[string]any{"file_refusal": map[string]any{"reason": "is_folder"}, "permission_decision": accept}},
		{"Read", "EACCES: permission denied, open '/w/x'", map[string]any{"permission_decision": accept}},
		{"Grep", "Path does not exist: /w/nope. Note: your current working directory is /w.", map[string]any{"file_refusal": map[string]any{"reason": "path_not_found"}, "permission_decision": accept}},
		{"Glob", "Directory does not exist: /w/nope. Note: your current working directory is /w.", map[string]any{"file_refusal": map[string]any{"reason": "folder_not_found"}, "permission_decision": accept}},
		{"Glob", "<tool_use_error>A relative pattern with a \"..\" folder matches nothing.</tool_use_error>", map[string]any{}},
	}
	for _, c := range cases {
		meta := map[string]any{}
		ccErrorMeta(meta, c.tool, c.out, "default", rule)
		if !reflect.DeepEqual(meta, c.want) {
			t.Errorf("%s %.40q:\n got %v\nwant %v", c.tool, c.out, meta, c.want)
		}
	}
	// A call that names no such tool keeps its call_ended alone.
	meta := map[string]any{"call_ended": "target_unavailable"}
	ccErrorMeta(meta, "read", "<tool_use_error>Error: No such tool available: read</tool_use_error>", "default", nil)
	if len(meta) != 1 {
		t.Errorf("unavailable tool: %v", meta)
	}
}

// OWN-122: the start of a hook's refusal, which tool_result_meta names
// (hook_framing.lead) and for which no permission_denied line is written.
func TestHookErrorLead(t *testing.T) {
	for text, want := range map[string]string{
		"PreToolUse:Bash hook error: not today":                  "PreToolUse:Bash hook error: ",
		"PreToolUse:mcp__s__t hook error: [x]: No stderr output": "PreToolUse:mcp__s__t hook error: ",
		"Permission to use Bash has been denied":                 "",
		"The command said: PreToolUse:Bash hook error: x":        "",
	} {
		if got := hookErrorLead(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// OWN-122: launch options of -p as Claude Code 2.1.358 reads them
// (live, parity scenario oddcli).
func TestPrintLaunchOptions358(t *testing.T) {
	o := &options{cont: true}
	if sel := printSelection(o, "/w", nil); !sel.print || !sel.cont {
		t.Errorf("printSelection: %+v", sel)
	}
	if _, err := agentsFlag(`{"x":{}}`, true); err == nil || err.Error() != "Error: Invalid --agents configuration:\nx.description: Invalid input: expected string, received undefined\nx.prompt: Invalid input: expected string, received undefined" {
		t.Errorf("--agents without fields: %v", err)
	}
	if _, err := agentsFlag(`{"x":{"description":"d","prompt":"p"}}`, true); err != nil {
		t.Errorf("--agents: %v", err)
	}
	if err := checkJSONSchemaFlag("[1]"); err == nil || err.Error() != "Error: --json-schema must be a JSON object" {
		t.Errorf("--json-schema [1]: %v", err)
	}
	link := daemonlink.NewFake()
	link.CallFn = func(method string, _, result any) error {
		if method != "agent.definitions.list" {
			return nil
		}
		return json.Unmarshal([]byte(`{"definitions":[{"name":"sxh"},{"name":"Explore"}]}`), result)
	}
	ctx := context.Background()
	if got := unknownAgentFlag(ctx, link, "s", "nope"); got != "--agent 'nope' not found. Available agents: sxh, Explore" {
		t.Errorf("--agent nope: %q", got)
	}
	if got := unknownAgentFlag(ctx, link, "s", "Explore") + unknownAgentFlag(ctx, link, "s", ""); got != "" {
		t.Errorf("--agent Explore: %q", got)
	}
}
