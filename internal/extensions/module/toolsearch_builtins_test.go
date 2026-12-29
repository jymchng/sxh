package extmodule_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
)

// TestBuiltinDeferral (TOOL-55..58): the rarely used built-ins are not in
// the first request, their names are announced, a call before loading
// with an input that does not fit the schema gets the validation error
// and Claude Code's "Load the tool first" text, one whose input fits
// runs (Claude Code 2.1.337), ToolSearch loads them (select and
// keywords) and from then on they are sent and callable.
func TestBuiltinDeferral(t *testing.T) {
	t.Parallel()
	on := true
	e := newEnv(t, envOpts{interactions: true, modules: deferralModules, configure: func(c *config.Config) { c.Tools.DeferBuiltins = &on; c.MCP.ToolSearch = "" }})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "t0", Tool: "TaskStop", Args: json.RawMessage(`{"task_id":5}`)},
		fake.ToolCallStep{CallID: "t0b", Tool: "TaskStop", Args: json.RawMessage(`{"task_id":"early"}`)},
		fake.ToolCallStep{CallID: "s1", Tool: "ToolSearch", Args: json.RawMessage(`{"query":"select:TaskStop"}`)},
		fake.ToolCallStep{CallID: "t1", Tool: "TaskStop", Args: json.RawMessage(`{"task_id":"nope"}`)},
		fake.ToolCallStep{CallID: "s2", Tool: "ToolSearch", Args: json.RawMessage(`{"query":"cron","max_results":2}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "plan it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 6 {
		t.Fatalf("requests = %d", len(reqs))
	}
	first := toolNames(reqs[0])
	for _, n := range []string{"TaskStop", "Monitor", "CronCreate", "EnterPlanMode", "NotebookEdit"} {
		if contains(first, n) {
			t.Fatalf("deferred %s sent in the first request: %v", n, first)
		}
	}
	if !contains(first, "ToolSearch") || !contains(first, "Read") || !contains(first, "AskUserQuestion") || !contains(first, "ScheduleWakeup") {
		t.Fatalf("first request tools = %v", first)
	}
	if !strings.Contains(modelContext(reqs[0]), "The following deferred tools are now available via ToolSearch.") ||
		!strings.Contains(modelContext(reqs[0]), "\nTaskStop\n") || !strings.Contains(modelContext(reqs[0]), "\nCronCreate\n") ||
		!strings.Contains(modelContext(reqs[0]), "\nEnterPlanMode\nExitPlanMode\n") {
		// Claude Code 2.1.351 lists ExitPlanMode deferred in default
		// mode too (parity harness agentbg.tui, teams.tui, permtool).
		t.Fatalf("deferred names not announced: %q", modelContext(reqs[0]))
	}
	notLoaded := lastToolResult(reqs[1])
	if !strings.HasPrefix(notLoaded, "<tool_use_error>InputValidationError: TaskStop failed due to the following issue:\nThe parameter `task_id` type is expected as `string` but provided as `number`\n\nThis tool's schema was not sent to the API") {
		t.Fatalf("not-loaded text = %q", notLoaded)
	}
	if res := lastToolResult(reqs[2]); res != "<tool_use_error>No task found with ID: early</tool_use_error>" {
		t.Fatalf("a not-loaded call whose input fits = %q", res)
	}
	if names := toolNames(reqs[2]); contains(names, "TaskStop") {
		t.Fatalf("a call does not load the tool: %v", names)
	}
	if !strings.Contains(notLoaded, "This tool's schema was not sent to the API — it was not in the discovered-tool set derived from message history.") ||
		!strings.Contains(notLoaded, `Load the tool first: call ToolSearch with query "select:TaskStop", then retry this call.`) ||
		!strings.Contains(notLoaded, "For reference, this tool's input schema is: {") {
		t.Fatalf("not-loaded text = %q", notLoaded)
	}
	if res := lastToolResult(reqs[3]); !strings.HasPrefix(res, "<functions>\n<function>{\"description\": ") || !strings.Contains(res, `"name": "TaskStop"`) {
		t.Fatalf("ToolSearch result = %q", res)
	}
	if names := toolNames(reqs[3]); !contains(names, "TaskStop") || contains(names, "CronCreate") || contains(names, "Monitor") {
		t.Fatalf("after loading tools = %v", names)
	}
	if res := lastToolResult(reqs[4]); res != "<tool_use_error>No task found with ID: nope</tool_use_error>" {
		t.Fatalf("TaskStop (called as TaskStop) result = %q", res)
	}
	if res := lastToolResult(reqs[5]); strings.Count(res, "<function>") != 2 || !strings.Contains(res, `"name": "Cron`) {
		t.Fatalf("keyword ToolSearch result = %q", res)
	}
	if names := toolNames(reqs[5]); !contains(names, "TaskStop") || !contains(names, "CronCreate") && !contains(names, "CronDelete") && !contains(names, "CronList") {
		t.Fatalf("keyword-loaded tools not sent: %v", names)
	}

	// tools.defer_builtins false keeps every built-in listed and offers no
	// ToolSearch (no MCP tool is deferred either).
	off := false
	e2 := newEnv(t, envOpts{interactions: true, modules: deferralModules, configure: func(c *config.Config) { c.Tools.DeferBuiltins = &off }})
	sid2 := e2.session(e2.c, "admin")
	e2.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	e2.run(e2.c, sid2, "hello")
	r := e2.d.Fake().Requests()[0]
	if names := toolNames(r); !contains(names, "TaskStop") || !contains(names, "CronCreate") || contains(names, "ToolSearch") || strings.Contains(modelContext(r), "deferred tools") {
		t.Fatalf("defer_builtins off: tools = %v", names)
	}

	// Tool search off ("false", Claude Code's standard mode) lists the
	// built-ins too: they are deferred only with tool search.
	e3 := newEnv(t, envOpts{interactions: true, modules: deferralModules, configure: func(c *config.Config) { c.Tools.DeferBuiltins = &on; c.MCP.ToolSearch = "false" }})
	sid3 := e3.session(e3.c, "admin")
	e3.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	e3.run(e3.c, sid3, "hello")
	r = e3.d.Fake().Requests()[0]
	if names := toolNames(r); !contains(names, "TaskStop") || contains(names, "ToolSearch") || strings.Contains(modelContext(r), "deferred tools") {
		t.Fatalf("tool search off: tools = %v", names)
	}
}

func deferralModules() []application.Module {
	return []application.Module{&application.ProcsModule{}, &application.SchedulerModule{}}
}

func TestNotLoadedText(t *testing.T) {
	d := tools.Definition{Name: "WebFetch", InputSchema: json.RawMessage("{\n \"type\": \"object\", \"properties\": {\"url\": {\"type\": \"string\"}}, \"required\": [\"url\"]\n}")}
	got := extmodule.NotLoadedText(d, json.RawMessage(`{}`))
	want := "InputValidationError: WebFetch failed due to the following issue:\nThe required parameter `url` is missing\n\n" +
		"This tool's schema was not sent to the API — it was not in the discovered-tool set derived from message history. " +
		"Without the schema in your prompt, typed parameters (arrays, numbers, booleans) get emitted as strings and the client-side parser rejects them. " +
		`Load the tool first: call ToolSearch with query "select:WebFetch", then retry this call. For reference, this tool's input schema is: {"type":"object","properties":{"url":{"type":"string"}},"required":["url"]}`
	if got != want {
		t.Fatalf("text = %q", got)
	}
	// HEAD-44: the validator's issue list goes beside the text, for
	// print mode's tool_use_result, which has no hint.
	wantIssues := "InputValidationError: [\n  {\n    \"expected\": \"string\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"url\"\n    ],\n    \"message\": \"Invalid input: expected string, received undefined\"\n  }\n]"
	if data := extmodule.NotLoadedData(d, json.RawMessage(`{}`)); data[tools.DataInputIssues] != wantIssues {
		t.Fatalf("issues = %q", data[tools.DataInputIssues])
	}
	if data := extmodule.NotLoadedData(d, json.RawMessage(`{"url":"https://example.com"}`)); data != nil {
		t.Fatalf("a fitting input has data %v", data)
	}
	hint := extmodule.NotLoadedFailureHint(tools.Definition{Name: "mcp__demo__echo", InputSchema: json.RawMessage(`{"type": "object"}`)})
	wantHint := "\n\nThis tool's input schema was not in your prompt when you called it. The input schema is: {\"type\":\"object\"}\n" +
		"If your input does not match this schema, correct it and call the tool again. If it matches, the error above has another cause. If the corrected call fails the same way, call ToolSearch with query \"select:mcp__demo__echo\" to load the tool, then call it again."
	if hint != wantHint {
		t.Fatalf("hint = %q", hint)
	}
}

// TestAlwaysLoadedToolSet (14-tui "Default tool list"; Claude Code
// 2.1.337): with tool search on, the tools sent whole are Claude Code's
// always-loaded ones; every other built-in sxh registers here is
// deferred behind ToolSearch. The names of Claude Code's list that this
// test daemon does not register (Agent, ListAgents, ReportFindings,
// Workflow: other modules) are not expected here, and no tool outside
// the list may be sent whole.
func TestAlwaysLoadedToolSet(t *testing.T) {
	t.Parallel()
	// Claude Code's default tool list (DeferredToolPlaceholder is its
	// stand-in for the deferred ones, not a tool sxh sends).
	always := map[string]bool{
		"Agent": true, "AskUserQuestion": true, "Bash": true, "Edit": true, "ListAgents": true, "Read": true,
		"ReportFindings": true, "ScheduleWakeup": true, "Skill": true, "ToolSearch": true, "Workflow": true, "Write": true,
	}
	for _, n := range extmodule.DeferredBuiltins {
		if always[n] {
			t.Fatalf("%s is deferred, but Claude Code always loads it", n)
		}
	}
	on := true
	e := newEnv(t, envOpts{interactions: true, modules: deferralModules, configure: func(c *config.Config) { c.Tools.DeferBuiltins = &on; c.MCP.ToolSearch = "true" }})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	sent := toolNames(e.d.Fake().Requests()[0])
	for _, n := range sent {
		// Glob and Grep are sxh's opt-in search tools (TestToolsOptIn);
		// they are not registered by default.
		if !always[n] {
			t.Errorf("%s is sent whole, but it is not in Claude Code's always-loaded set (sent: %v)", n, sent)
		}
	}
	for _, n := range []string{"AskUserQuestion", "Bash", "Edit", "Read", "ScheduleWakeup", "Skill", "ToolSearch", "Write"} {
		if !contains(sent, n) {
			t.Errorf("%s is always loaded in Claude Code, but was not sent (sent: %v)", n, sent)
		}
	}
}
