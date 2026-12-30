package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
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
		// Live 2.1.358, parity run oddwt.
		{"ExitWorktree", "<tool_use_error>No-op: there is no active EnterWorktree session to exit. This tool only</tool_use_error>", map[string]any{"file_refusal": map[string]any{"reason": "no_worktree"}}},
		{"EnterWorktree", "Cannot create a worktree: not in a git repository", map[string]any{"permission_decision": map[string]any{"decision": "accept", "source": "config"}}},
		{"Write", "<tool_use_error>This agent is isolated in the worktree /w/x. Edit the worktree copy</tool_use_error>", map[string]any{}},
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

// OWN-122: --max-budget-usd with a model that has no price says so on
// stderr, once.
func TestUnpricedBudgetWarning(t *testing.T) {
	usage := func(unpriced int64) *client.SessionUsage {
		return &client.SessionUsage{ByModel: []client.ModelUsage{
			{Provider: "anthropic", Model: "claude-opus-5-6", UsageTotals: client.UsageTotals{Requests: 3, UnpricedRequests: unpriced}},
			{Provider: "anthropic", Model: "priced-model", UsageTotals: client.UsageTotals{Requests: 2, Priced: true}},
		}}
	}
	want := "Warning: --max-budget-usd cannot be enforced: no price is configured for claude-opus-5-6, so its calls count as $0 and the limit may never be reached. Set the price in the settings (providers.anthropic.models[].pricing, or the managed modelPricing)."
	if got := unpricedBudgetWarning(usage(3), usage(2)); got != want {
		t.Errorf("warning: %q", got)
	}
	if got := unpricedBudgetWarning(usage(2), usage(2)) + unpricedBudgetWarning(usage(0), nil); got != "" {
		t.Errorf("warning without a new unpriced call: %q", got)
	}
	link := daemonlink.NewFake()
	link.CallFn = func(method string, _, result any) error {
		if method != "session.usage" {
			return nil
		}
		b, _ := json.Marshal(usage(1))
		return json.Unmarshal(b, result)
	}
	var errw bytes.Buffer
	r := headlessRun{maxBudget: 1, link: link, errw: &errw, budgetWarned: new(bool)}
	calls, cost := 0, 0.0
	for i := 0; i < 2; i++ {
		r.limitHit(context.Background(), usageEvent("t1", "tool_use", 0), "t1", false, &calls, &cost, nil)
	}
	if got := errw.String(); got != want+"\n" {
		t.Errorf("stderr: %q", got)
	}
}

// OWN-122 (a-stream-sequence-oddhooks): a run whose settings turn every
// hook off starts with Claude Code 2.1.358's system/ui_invalidate line,
// before the init (parity run oddhooks/disabled).
func TestUIInvalidateBeforeInitWhenHooksAreOff(t *testing.T) {
	for _, disabled := range []string{"", "settings", "managed"} {
		f := daemonlink.NewFake()
		f.Respond("hooks.list", map[string]any{"hooks": []any{}, "disabled": disabled})
		var out bytes.Buffer
		r := headlessRun{link: f, out: &out, errw: io.Discard, sid: "s", format: formatStreamJSON, cc: newCCOut("s"),
			caps: daemonlink.Capabilities{Features: map[string]bool{"hooks_state": true}}}
		r.cc.newTurn(func() any { return r.initMessage(context.Background(), state.New()) })
		r.emit(map[string]any{"type": "assistant"})
		var subtypes []string
		for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) != nil {
				t.Fatalf("line %q", l)
			}
			st, _ := m["subtype"].(string)
			subtypes = append(subtypes, st)
			if st == "ui_invalidate" && (m["event"] != "ui.render" || m["type"] != "system" || m["session_id"] != "s" || m["uuid"] == nil) {
				t.Errorf("ui_invalidate line: %v", m)
			}
		}
		want := "init,"
		if disabled != "" {
			want = "ui_invalidate,init,"
		}
		if got := strings.Join(subtypes, ","); got != want {
			t.Errorf("disabled %q: lines %q, want %q", disabled, got, want)
		}
	}
}

// OWN-122: the stream lines of hooks as Claude Code 2.1.358 writes them
// (live, parity scenario oddhooks): what a hook says, a run a hook
// ended, Stop hooks that fail, block and are overridden.
func TestHookStreamLines358(t *testing.T) {
	var out bytes.Buffer
	r := headlessRun{out: &out, errw: io.Discard, sid: "s", format: formatStreamJSON, cc: newCCOut("s")}
	hook := func(payload string) state.Event {
		return state.Event{Envelope: events.Envelope{Type: "hook.executed", Payload: []byte(payload)}}
	}
	lines := func() []map[string]any {
		var got []map[string]any
		for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) == nil {
				got = append(got, m)
			}
		}
		out.Reset()
		return got
	}
	r.ccHook(hook(`{"event":"PreToolUse","tool":"Bash","system_message":"a system message"}`))
	if got := lines(); len(got) != 1 || got[0]["subtype"] != "informational" || got[0]["content"] != "PreToolUse:Bash says: a system message" || got[0]["level"] != "notice" {
		t.Errorf("systemMessage: %v", got)
	}
	// Nor is what a hook that ran in the background says
	// (oddhooks/pre-async-slow).
	r.ccHook(hook(`{"event":"PreToolUse","tool":"Bash","system_message":"later","background":true}`))
	if got := lines(); len(got) != 0 {
		t.Errorf("a background hook's systemMessage: %v", got)
	}
	// What a SessionStart or Setup hook says is not written, and its
	// two lines stay together before the init (a-stream-sequence-oddhooks,
	// parity runs oddhooks/start-ctx and setup-sys).
	inits := 0
	r.cc.newTurn(func() any { inits++; return map[string]any{"type": "system", "subtype": "init"} })
	r.ccHook(hook(`{"event":"SessionStart","system_message":"start sys","stdout":"{}"}`))
	r.ccHook(hook(`{"event":"Setup","matcher":"init","system_message":"setup sys"}`))
	if got := lines(); len(got) != 4 || inits != 0 || got[0]["subtype"] != "hook_started" || got[1]["subtype"] != "hook_response" ||
		got[2]["hook_name"] != "Setup:init" || got[3]["subtype"] != "hook_response" {
		t.Errorf("SessionStart and Setup systemMessage: %v (init written %d times)", got, inits)
	}
	r.cc.initDone, r.cc.init = true, nil
	r.ccHook(hook(`{"event":"PreToolUse","tool":"Bash","stopped":true}`))
	if r.cc.hookStopped != "hook_stopped" {
		t.Errorf("PreToolUse continue false: %q", r.cc.hookStopped)
	}
	r.ccHook(hook(`{"event":"Stop","stopped":true}`))
	if r.cc.hookStopped != "stop_hook_prevented" {
		t.Errorf("Stop continue false: %q", r.cc.hookStopped)
	}
	lines()
	// A Stop hook that fails without blocking: the notification, once.
	r.ccHook(hook(`{"event":"Stop","exit_code":1,"stderr":"stop warn"}`))
	r.ccHook(hook(`{"event":"Stop","exit_code":1,"stderr":"stop warn"}`))
	if got := lines(); len(got) != 1 || got[0]["subtype"] != "notification" || got[0]["key"] != "stop-hook-error" || got[0]["text"] != "stop hook problem · ctrl+o to see" || got[0]["priority"] != "immediate" {
		t.Errorf("Stop hook exit 1: %v", got)
	}
	// Blocking Stop hooks: their feedback as a synthetic user message.
	r.cc.stopProblem = false
	r.ccStopFeedback([]string{"Stop hook feedback:\n[echo again >&2; exit 2]: again\n"})
	got := lines()
	if len(got) != 2 || got[0]["type"] != "user" || got[0]["isSynthetic"] != true || got[1]["key"] != "stop-hook-error" {
		t.Fatalf("feedback: %v", got)
	}
	if fb, _ := got[0]["hook_feedback"].(map[string]any); fb["event"] != "Stop" || fb["text_at"] != 20.0 {
		t.Errorf("hook_feedback: %v", got[0])
	}
	// The continuation is the run's next turn.
	var gf goalFollow
	gf.event(state.Event{Envelope: events.Envelope{Type: "hook.stop_continues", Payload: []byte(`{"turn_id":"t1","blocks":1,"feedback":["Stop hook feedback:\nx"]}`)}})
	if !gf.follows() || !gf.stopWaiting("t1") || gf.stopWaiting("t2") {
		t.Errorf("follow: %+v", gf)
	}
	// Overridden: the last feedback, the two notices, an empty result.
	over := state.Event{Envelope: events.Envelope{Type: "hook.stop_overridden", Payload: []byte(`{"turn_id":"t9","blocks":9,"message":"A hook blocked","feedback":["Stop hook feedback:\nx"]}`)}}
	turns := r.cc.goalTurns
	r.ccStopOverridden(over)
	if got := lines(); len(got) != 3 || got[0]["type"] != "user" || got[1]["subtype"] != "informational" || got[2]["key"] != "stop-hook-block-cap" || !r.cc.stopOverridden || r.cc.goalTurns != turns+1 {
		t.Errorf("overridden: %v", got)
	}
}

// OWN-122: the parts and the decision of a worktree tool's result
// (Claude Code 2.1.358, live, 2026-12-30).
func TestWorktreeResultMeta(t *testing.T) {
	for out, want := range map[string][]map[string]any{
		"Created worktree at \u201c/w\u201d on branch \u201cb\u201d. The session is now working in the worktree. Use ExitWorktree to leave mid-session.": {{"kind": "other", "length": 39}, {"kind": "wording", "length": 83}},
		"Entered worktree at \u201c/w\u201d on branch \u201cb\u201d. This agent's working directory":                                                     {{"kind": "other", "length": 70}},
		"Cannot enter worktree: /w": nil,
	} {
		if got := ccWorktreeParts(out); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", out, got, want)
		}
	}
	for _, c := range []struct{ name, mode, by, want string }{
		{"EnterWorktree", "default", "", ""}, {"ExitWorktree", "default", "", ""}, {"EnterWorktree", "default", "EnterWorktree", "rule"},
		{"EnterWorktree", "bypassPermissions", "", "mode"}, {"Write", "default", "", "rule"},
	} {
		content := json.RawMessage(`{"allowed_rule":"` + c.by + `"}`)
		d := ccAcceptDecision(c.mode, content)
		ccWorktreeDecision(c.name, d, content)
		if got, _ := d["reason_type"].(string); got != c.want {
			t.Errorf("%+v: %v", c, d)
		}
	}
}
