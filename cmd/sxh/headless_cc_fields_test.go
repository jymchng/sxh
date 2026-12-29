package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// HEAD-44: a Read's tool_use_result as Claude Code 2.1.358 writes it
// (live, parity runs oddread, oddedit2, readbig).
func TestCCReadResultFields(t *testing.T) {
	read := func(out, content string) map[string]any {
		res := ccToolUseResult("Read", json.RawMessage(`{"file_path":"/w/a.txt"}`), out)
		got, _ := ccResultData("Read", json.RawMessage(`{"file_path":"/w/a.txt"}`), res, out, json.RawMessage(content)).(map[string]any)
		file, _ := got["file"].(map[string]any)
		return file
	}
	// A file that is not UTF-8 text: the text without its note.
	f := read("1\tcaf\ufffd\n2\tsecond\n3\t\n\n[This file is not valid UTF-8: x.]", `{"read":{"type":"text","lines":3,"start_line":1,"total_lines":3,"not_text":"not_utf8"}}`)
	if f["content"] != "caf\ufffd\nsecond\n" || f["numLines"] != 3 || f["totalLines"] != 3 || f["notText"] != "not_utf8" {
		t.Errorf("not text: %s", asJSON(t, f))
	}
	f = read("1\ta b\n2\tline\n3\t\n\n[This file has NUL bytes: x.]", `{"read":{"type":"text","lines":3,"start_line":1,"total_lines":3,"not_text":"nul","text":"a\u0000b\nline\n"}}`)
	if f["content"] != "a\x00b\nline\n" || f["numLines"] != 3 || f["notText"] != "nul" {
		t.Errorf("nul: %s", asJSON(t, f))
	}
	// A range: the lines of the whole file.
	f = read("2\tsecond line", `{"read":{"type":"text","lines":1,"start_line":2,"total_lines":4}}`)
	if f["content"] != "second line" || f["numLines"] != 1 || f["startLine"] != 2 || f["totalLines"] != 4 {
		t.Errorf("range: %s", asJSON(t, f))
	}
	if _, ok := f["truncatedByTokenCap"]; ok {
		t.Errorf("range: %s", asJSON(t, f))
	}
	// An empty file and an offset past the end have no content.
	f = read("<system-reminder>Warning: the file exists but the contents are empty.</system-reminder>", `{"read":{"type":"text","lines":0,"start_line":1,"total_lines":0}}`)
	if f["content"] != "" || f["numLines"] != 1 || f["startLine"] != 1 || f["totalLines"] != 1 {
		t.Errorf("empty: %s", asJSON(t, f))
	}
	f = read("<system-reminder>Warning: the file exists but is shorter than the provided offset (100). The file has 4 lines.</system-reminder>", `{"read":{"type":"text","lines":0,"start_line":100,"total_lines":4}}`)
	if f["content"] != "" || f["numLines"] != 0 || f["startLine"] != 100 || f["totalLines"] != 4 {
		t.Errorf("past the end: %s", asJSON(t, f))
	}
	// A whole-file read the token limit cut.
	f = read("1\tx\n2\tx", `{"read":{"type":"text","lines":2,"start_line":1,"total_lines":2501,"partial":true}}`)
	if f["totalLines"] != 2501 || f["truncatedByTokenCap"] != true {
		t.Errorf("partial: %s", asJSON(t, f))
	}
	// A result that carries its object is written as it is.
	nb := ccResultData("Read", nil, "text", "<cell id=\"c1\">x</cell id=\"c1\">", json.RawMessage(`{"tool_use_result":{"type":"notebook","file":{"filePath":"/w/n.ipynb","cells":[{"cell_id":"c1"}]}}}`))
	if got := asJSON(t, nb); got != `{"file":{"cells":[{"cell_id":"c1"}],"filePath":"/w/n.ipynb"},"type":"notebook"}` {
		t.Errorf("notebook: %s", got)
	}
	if blocks := ccResultBlocks("Read", nil, nb, "cells", false); len(blocks) != 1 || asJSON(t, blocks) != `[{"text":"cells","type":"text"}]` {
		t.Errorf("notebook blocks: %s", asJSON(t, blocks))
	}
}

// HEAD-44: Bash and NotebookEdit result fields (parity runs oddbash2,
// oddedit2, sandbox/dis-allowed, oddtools).
func TestCCBashAndNotebookResultFields(t *testing.T) {
	bash := func(input, content string) map[string]any {
		res := ccToolUseResult("Bash", json.RawMessage(input), "out")
		got, _ := ccResultData("Bash", json.RawMessage(input), res, "out", json.RawMessage(content)).(map[string]any)
		return got
	}
	r := bash(`{"command":"touch a && rm a"}`, `{}`)
	if r["noOutputExpected"] != true || r["returnCodeInterpretation"] != nil || r["dangerouslyDisableSandbox"] != nil {
		t.Errorf("silent: %s", asJSON(t, r))
	}
	r = bash(`{"command":"grep -c x f","dangerouslyDisableSandbox":true}`, `{"return_code_interpretation":"No matches found"}`)
	if r["noOutputExpected"] != false || r["returnCodeInterpretation"] != "No matches found" || r["exitMeaning"] != "no_match" || r["dangerouslyDisableSandbox"] != true {
		t.Errorf("grep: %s", asJSON(t, r))
	}
	for note, want := range map[string]string{"Files differ": "files_differ", "Condition is false": "condition_false", "Some directories were inaccessible": "partly_inaccessible"} {
		c, _ := json.Marshal(map[string]any{"return_code_interpretation": note})
		if r = bash(`{"command":"x","dangerouslyDisableSandbox":false}`, string(c)); r["exitMeaning"] != want || r["dangerouslyDisableSandbox"] != false {
			t.Errorf("%s: %s", note, asJSON(t, r))
		}
	}
	nb := ccResultData("NotebookEdit", json.RawMessage(`{"notebook_path":"/w/n.ipynb","new_source":"y","cell_id":"c1"}`), "Updated cell c1 with y", "Updated cell c1 with y",
		json.RawMessage(`{"notebook":{"edit_mode":"replace","cell_id":"c1","cell_type":"code","language":"python","new_source":"y","old_source":"x","old_cell_type":"code","original_file":"{a}","updated_file":"{b}"}}`))
	want := `{"cell_id":"c1","cell_type":"code","edit_mode":"replace","error":"","language":"python","new_source":"y","notebook_path":"/w/n.ipynb","old_cell_type":"code","old_source":"x","original_file":"{a}","updated_file":"{b}"}`
	if got := asJSON(t, nb); got != want {
		t.Errorf("notebook edit:\n got %s\nwant %s", got, want)
	}
}

// HEAD-44: tool_result_meta of a refused Read and of allowed calls
// (parity runs readbig, oddread2, oddbg3, oddhooks).
func TestCCResultMetaFields(t *testing.T) {
	meta := map[string]any{"id": "t1"}
	ccErrorMeta(meta, "Read", "File content (50743 tokens) exceeds maximum allowed tokens (25000). That count is for the range asked for. With this offset, set limit to 13639 or less.", "default", json.RawMessage(`{"allowed_by":"rule"}`))
	if asJSON(t, meta["file_refusal"]) != `{"reason":"part_too_large"}` {
		t.Errorf("part too large: %s", asJSON(t, meta))
	}
	meta = map[string]any{"id": "t1"}
	ccErrorMeta(meta, "Read", "File content (340.7KB) exceeds maximum allowed size (256KB). Use offset and limit parameters.", "default", json.RawMessage(`{"read":{"file_bytes":348894}}`))
	if asJSON(t, meta["file_refusal"]) != `{"bytes":348894,"reason":"too_large"}` {
		t.Errorf("too large: %s", asJSON(t, meta))
	}
	for by, want := range map[string]string{
		"hook":       `{"decision":"accept","reason_type":"hook","source":"hook"}`,
		"rule_parts": `{"decision":"accept","reason_type":"subcommandResults","source":"config"}`,
		"rule":       `{"decision":"accept","reason_type":"rule","source":"config"}`,
	} {
		c, _ := json.Marshal(map[string]any{"allowed_by": by})
		if got := asJSON(t, ccAcceptDecision("default", c)); got != want {
			t.Errorf("%s: %s", by, got)
		}
	}
	// Claude Code 2.1.358 (live, parity runs oddguard, oddbg3 and a
	// probe under exact, prefix and whole-tool rules in the default,
	// acceptEdits and dontAsk modes): "rule" for a rule on the whole
	// tool or the command itself, "subcommandResults" for whatever else
	// ran; bypass mode keeps "mode", the sandbox "other", a hook "hook".
	for _, tc := range []struct{ mode, by, rule, command, want string }{
		{"default", "rule", "Bash(echo *)", "echo a; echo b", "subcommandResults"},
		{"default", "rule", "Bash(echo *)", "echo a", "subcommandResults"},
		{"default", "rule", "Bash(echo:*)", "echo a", "subcommandResults"},
		{"default", "rule", "Bash(rm:*)", "rm -rf build", "subcommandResults"},
		{"default", "rule", "Bash(echo a)", "echo a", "rule"},
		{"default", "rule", "Bash(echo a)", "echo a; echo b", "subcommandResults"},
		{"default", "rule", "Bash", "rm t.txt; echo x", "rule"},
		{"default", "rule", "Bash(*)", "rm t.txt; echo x", "rule"},
		{"default", "rule", "", "echo a", "rule"},
		{"default", "rule_parts", "", "echo a; ls", "subcommandResults"},
		{"default", "read_only", "", "ls sub", "subcommandResults"},
		{"acceptEdits", "", "", "rm -rf build", "subcommandResults"},
		{"acceptEdits", "read_only", "", "ls sub", "subcommandResults"},
		{"acceptEdits", "rule", "Bash", "rm -rf build", "rule"},
		{"acceptEdits", "rule", "Bash(echo:*)", "echo a", "subcommandResults"},
		{"dontAsk", "rule", "Bash", "ls sub", "rule"},
		{"dontAsk", "rule", "Bash(rm:*)", "rm -rf build", "subcommandResults"},
		{"dontAsk", "read_only", "", "ls sub", "subcommandResults"},
		{"plan", "read_only", "", "ls sub", "subcommandResults"},
		{"plan", "rule", "Bash", "ls sub", "subcommandResults"},
		{"acceptEdits", "rule", "Bash(rm -rf build)", "rm -rf build", "rule"},
		{"acceptEdits", "rule", "Bash(echo a)", "echo a > o.txt", "rule"},
		{"acceptEdits", "rule", "Bash(echo:*)", "echo a > o.txt", "subcommandResults"},
		{"auto", "", "", "rm -rf build", "mode"},
		{"auto", "read_only", "", "ls sub", "subcommandResults"},
		{"auto", "rule", "Bash(rm:*)", "rm -rf build", "subcommandResults"},
		{"auto", "rule", "Bash(rm -rf build)", "rm -rf build", "rule"},
		{"auto", "rule", "Bash", "rm -rf build", "mode"},
		{"bypassPermissions", "", "", "rm -rf build", "mode"},
		{"bypassPermissions", "rule", "Bash", "rm -rf build", "mode"},
		{"default", "sandbox", "", "ls", "other"},
		{"dontAsk", "sandbox", "", "ls", "other"},
		{"dontAsk", "hook", "", "ls", "hook"},
	} {
		m := map[string]any{}
		if tc.by != "" {
			m["allowed_by"] = tc.by
		}
		if tc.rule != "" {
			m["allowed_rule"] = tc.rule
		}
		c, _ := json.Marshal(m)
		in, _ := json.Marshal(map[string]any{"command": tc.command})
		if got := ccBashDecision(tc.mode, c, in)["reason_type"]; got != tc.want {
			t.Errorf("%s, %s %s, %q: %v, want %s", tc.mode, tc.by, tc.rule, tc.command, got, tc.want)
		}
	}
	if !ccInputChanged(json.RawMessage(`{"input_changed":true}`)) || ccInputChanged(json.RawMessage(`{}`)) {
		t.Error("input_changed")
	}
	if got := ccInputIssues(json.RawMessage(`{"input_issues":"InputValidationError: []"}`)); got != "InputValidationError: []" {
		t.Errorf("input issues: %q", got)
	}
}

// HEAD-44, HEAD-45: tool_use_meta of a call (parity runs sdk/mcp,
// mcphang/search, oddtools, oddmcp).
func TestCCToolUseMeta(t *testing.T) {
	known := map[string]bool{"Read": true, "Bash": true, "mcp__calc__add": true, "mcp__odd__get_file_info": true, "mcp__odd__get__x": true,
		"mcp__odd__annot": true, "mcp__odd__dot_name": true}
	listed := map[string]ccListedTool{
		"mcp__calc__add":          {Name: "add", ToolName: "mcp__calc__add", server: "calc"},
		"mcp__odd__get_file_info": {Name: "get_file_info", ToolName: "mcp__odd__get_file_info", server: "odd"},
		"mcp__odd__annot":         {Name: "annot", ToolName: "mcp__odd__annot", AnnotationTitle: "read only one", server: "odd"},
		"mcp__odd__dot_name":      {Name: "dot.name", ToolName: "mcp__odd__dot_name", server: "odd"},
	}
	cases := []struct{ name, want string }{
		{"Read", `null`},
		{"read", `{"display_name":"Read","id":"t1"}`},
		{"bash", `{"display_name":"Bash","id":"t1"}`},
		{"web_fetch", `{"display_name":"Web Fetch","id":"t1"}`},
		{"notebookedit", `{"display_name":"Notebookedit","id":"t1"}`},
		{"readFile", `{"display_name":"ReadFile","id":"t1"}`},
		{"Nope", `null`},
		{"mcp__calc__add", `{"display_name":"Add","id":"t1","server_display_name":"calc","tool_name":"add"}`},
		{"mcp__odd__get_file_info", `{"display_name":"Get File Info","id":"t1","server_display_name":"odd","tool_name":"get_file_info"}`},
		{"mcp__odd__get__x", `{"display_name":"X","id":"t1","server_display_name":"odd","tool_name":"get__x"}`},
		{"mcp__odd__annot", `{"display_name":"read only one","id":"t1","server_display_name":"odd","tool_name":"annot"}`},
		{"mcp__odd__dot_name", `{"display_name":"Dot Name","id":"t1","server_display_name":"odd","tool_name":"dot.name"}`},
		{"mcp__odd__dot.name", `{"display_name":"Dot.Name","id":"t1"}`},
		{"mcp__hang__anything", `{"display_name":"Anything","id":"t1"}`},
		{"mcp__nosrv__get_thing", `{"display_name":"Get Thing","id":"t1"}`},
		{"mcp__broken", `null`},
	}
	for _, c := range cases {
		if got := asJSON(t, ccToolUseMeta("t1", c.name, known, listed)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	for name, want := range map[string]string{"list-items": "List-Items", "UPPER": "UPPER", "x": "X", "snake_Case_MIX": "Snake Case MIX",
		"a1_b2": "A1 B2", "x-y_z": "X-Y Z", "_lead": " Lead", "trail_": "Trail ", "CamelCaseTool": "CamelCaseTool"} {
		if got := ccShownName(name); got != want {
			t.Errorf("shown name of %q = %q, want %q", name, got, want)
		}
	}
	if m := ccToolUseMeta("t1", "read", nil, nil); m != nil {
		t.Errorf("tools not known: %v", m)
	}
}

// HEAD-44: the results of ToolSearch, SendMessage, CronCreate and
// AskUserQuestion (parity runs oddtools, mcphang/search, sdk/cron,
// sdk/question, sdk/unanswered).
func TestCCToolResultObjects(t *testing.T) {
	var search any
	_ = json.Unmarshal([]byte(`{"matches":["Monitor","CronList"],"query":"x","total_deferred_tools":11}`), &search)
	if got := asJSON(t, ccResultBlocks("ToolSearch", nil, search, "<functions>", true)); got != `[{"tool_name":"Monitor","type":"tool_reference"},{"tool_name":"CronList","type":"tool_reference"}]` {
		t.Errorf("references: %s", got)
	}
	if b := ccResultBlocks("ToolSearch", nil, search, "<functions>", false); b != nil {
		t.Errorf("a provider sent the text: %v", b)
	}
	out := `{"success":false,"message":"No agent named 'nobody' is reachable.\nUse ListAgents to see everyone you can message."}`
	send, _ := ccSendResult(json.RawMessage(`{"to":"nobody","message":"hi"}`), out, out).(map[string]any)
	if send["success"] != false || send["display"] != "Not sent \u2014 no agent named 'nobody' is reachable." || !strings.HasPrefix(send["message"].(string), "No agent named") {
		t.Errorf("send: %s", asJSON(t, send))
	}
	if got := ccSendResult(nil, "plain", "plain"); got != "plain" {
		t.Errorf("no JSON: %v", got)
	}
	var in map[string]any
	_ = json.Unmarshal(ccSendInput(json.RawMessage(`{"to":"nobody","message":"hi"}`)), &in)
	if !reflect.DeepEqual(in, map[string]any{"to": "nobody", "message": "hi", "type": "message", "recipient": "nobody", "recipient_kind": "name", "content": "hi"}) {
		t.Errorf("send input: %v", in)
	}
	// Live, probe sm of round 7: every form of the input.
	for given, want := range map[string]string{
		`{}`:                          `{}`,
		`{"to":"nobody"}`:             `{"to":"nobody"}`,
		`{"to":"*","message":"all"}`:  `{"content":"all","message":"all","recipient":"*","recipient_kind":"name","to":"*","type":"message"}`,
		`{"to":"","message":"x"}`:     `{"content":"x","message":"x","recipient":"","recipient_kind":"name","to":"","type":"message"}`,
		`{"to":"main","message":"m"}`: `{"content":"m","message":"m","recipient":"main","recipient_kind":"main","to":"main","type":"message"}`,
		`{"to":"a1234567890abcdef","message":"m"}`:                                                `{"content":"m","message":"m","recipient":"a1234567890abcdef","recipient_kind":"agent","to":"a1234567890abcdef","type":"message"}`,
		`{"to":"team-lead","message":"m"}`:                                                        `{"content":"m","message":"m","recipient":"team-lead","recipient_kind":"name","to":"team-lead","type":"message"}`,
		`{"to":"a","message":{"type":"shutdown_request"}}`:                                        `{"message":{"type":"shutdown_request"},"recipient":"a","recipient_kind":"name","to":"a","type":"shutdown_request"}`,
		`{"to":"a","message":{"type":"plan_approval_response","request_id":"r1","approve":true}}`: `{"approve":true,"message":{"type":"plan_approval_response","request_id":"r1","approve":true},"recipient":"a","recipient_kind":"name","request_id":"r1","to":"a","type":"plan_approval_response"}`,
		`{"to":"a","message":"m","type":"message"}`:                                               `{"to":"a","message":"m","type":"message"}`,
	} {
		if got := string(ccSendInput(json.RawMessage(given))); got != want {
			t.Errorf("send input %s:\n got %s\nwant %s", given, got, want)
		}
	}
	if !ccAllowedByRule(json.RawMessage(`{"allowed_rule":"SendMessage"}`)) || ccAllowedByRule(json.RawMessage(`{}`)) {
		t.Error("allowed_rule is not read")
	}
	cron := ccCronResult(json.RawMessage(`{"data":{"id":"a0ce7d0b","human_schedule":"* * * * *","recurring":false,"durable":false,"next_run_at":"2026-12-29T10:14:00Z"}}`))
	if got := asJSON(t, cron); got != `{"durable":false,"humanSchedule":"* * * * *","id":"a0ce7d0b","nextFireAt":1798539240000,"recurring":false}` {
		t.Errorf("cron: %s", got)
	}
	if ccCronResult(json.RawMessage(`{}`)) != nil {
		t.Error("cron without data")
	}
	var q any
	_ = json.Unmarshal([]byte(`{"questions":[{"question":"Which color?"}],"answers":{"Which color?":"Blue"}}`), &q)
	parts := ccQuestionParts(`Your questions have been answered: "Which color?"="Blue". You can now continue with these answers in mind.`, q)
	if got := asJSON(t, parts); got != `[{"kind":"wording","length":35},{"kind":"wording","length":1},{"kind":"question","length":12},{"kind":"wording","length":3},{"kind":"answer","length":4},{"kind":"wording","length":1},{"kind":"wording","length":50}]` {
		t.Errorf("question parts: %s", got)
	}
	if got := asJSON(t, ccQuestionParts("The user did not answer the questions.", q)); got != `[{"kind":"empty","length":38}]` {
		t.Errorf("unanswered parts: %s", got)
	}
	if p := ccQuestionParts(`The user answered: "Which color?"="Blue" notes: x.`, q); p != nil {
		t.Errorf("another sentence: %v", p)
	}
}

// HEAD-45: an MCP tool's result in the stream (Claude Code 2.1.358,
// live, probes mc, md and me of round 7; parity run oddmcp).
func TestCCMCPResult(t *testing.T) {
	for _, c := range []struct{ name, out, item, content, result string }{
		{"blocks", "first\nsecond", `{"parts":[{"type":"text","text":"first"},{"type":"text","text":"second"}]}`,
			`[{"text":"first","type":"text"},{"text":"second","type":"text"}]`, `[{"text":"first","type":"text"},{"text":"second","type":"text"}]`},
		{"image", "x", `{"parts":[{"type":"image","media_type":"image/png","data":"AAAA"},{"type":"text","text":"[Image: source: /p.png]"}]}`,
			`[{"source":{"data":"AAAA","media_type":"image/png","type":"base64"},"type":"image"},{"text":"[Image: source: /p.png]","type":"text"}]`,
			`[{"source":{"data":"AAAA","media_type":"image/png","type":"base64"},"type":"image"},{"text":"[Image: source: /p.png]","type":"text"}]`},
		{"no parts", "cut text", `{}`, `[{"text":"cut text","type":"text"}]`, `[{"text":"cut text","type":"text"}]`},
		{"structured", `{"n":7}`, `{"structured_content":{"n":7}}`, `"{\"n\":7}"`, `{"content":"{\"n\":7}","structuredContent":{"n":7}}`},
		{"structured with meta", `{"n":1}`, `{"structured_content":{"n":1},"mcp_meta":{"k":"v"}}`, `"{\"n\":1}"`, `{"_meta":{"k":"v"},"content":"{\"n\":1}","structuredContent":{"n":1}}`},
		{"empty", "", `{}`, `"(mcp__odd__t completed with no output)"`, `[]`},
		{"empty with meta", "", `{"mcp_meta":{"k":"v"}}`, `"(mcp__odd__t completed with no output)"`, `{"_meta":{"k":"v"},"content":[]}`},
		{"links", "l", `{"parts":[{"type":"text","text":"l"}],"resource_links":[{"uri":"file:///y.txt","name":"y.txt"}],"mcp_meta":{"k":"v"}}`,
			`[{"text":"l","type":"text"}]`, `{"_meta":{"k":"v"},"content":[{"text":"l","type":"text"}],"resourceLinks":[{"name":"y.txt","uri":"file:///y.txt"}]}`},
	} {
		content, result := ccMCPResult("mcp__odd__t", c.out, json.RawMessage(c.item))
		if got := asJSON(t, content); got != c.content {
			t.Errorf("%s: content %s, want %s", c.name, got, c.content)
		}
		if got := asJSON(t, result); got != c.result {
			t.Errorf("%s: tool_use_result %s, want %s", c.name, got, c.result)
		}
	}
	// A failure: where it points, the error without the note, and its
	// blocks when it has pictures.
	block, meta := map[string]any{"content": "bad\n\nnote"}, map[string]any{}
	var result any = "Error: bad\n\nThis tool's input schema was not in your prompt when you called it. The input schema is: {}"
	ccMCPError(block, meta, &result, json.RawMessage(`{"mcp_error_source":"downstream_error","parts":[{"type":"text","text":"bad\n\nnote"},{"type":"image","media_type":"image/png","data":"AAAA"}]}`))
	if result != "Error: bad" || meta["mcp_error_source"] != "downstream_error" {
		t.Errorf("failure: result %q, meta %v", result, meta)
	}
	if got, want := asJSON(t, block["content"]), `[{"text":"bad\n\nnote","type":"text"},{"source":{"data":"AAAA","media_type":"image/png","type":"base64"},"type":"image"}]`; got != want {
		t.Errorf("failure blocks: %s, want %s", got, want)
	}
	block, meta, result = map[string]any{"content": "rpc went wrong"}, map[string]any{}, "Error: rpc went wrong"
	ccMCPError(block, meta, &result, json.RawMessage(`{"mcp_error_source":"downstream_error"}`))
	if block["content"] != "rpc went wrong" || result != "Error: rpc went wrong" {
		t.Errorf("plain failure: %v, %v", block, result)
	}
	// The MCP tools of init: their names without regard to case.
	got := ccToolNames([]string{"mcp__odd__UPPER", "mcp__odd___lead", "Read", "mcp__odd__x", "mcp__odd__titled", "mcp__odd__CamelCaseTool", "mcp__odd__blobres", "Bash"})
	if want := "Bash,Read,mcp__odd___lead,mcp__odd__blobres,mcp__odd__CamelCaseTool,mcp__odd__titled,mcp__odd__UPPER,mcp__odd__x"; strings.Join(got, ",") != want {
		t.Errorf("init tools: %v, want %s", got, want)
	}
}
