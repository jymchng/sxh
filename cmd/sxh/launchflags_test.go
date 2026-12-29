package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

// CONF-48: --mcp-config takes JSON strings or files (several, merged),
// with Claude Code's errors; --strict-mcp-config goes along. Both reach
// the session as mcp_config and strict_mcp_config.
func TestMCPConfigFlags(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "m.json")
	_ = os.WriteFile(file, []byte(`{"mcpServers":{"b":{"command":"y"},"a":{"command":"z"}}}`), 0o600)
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{bad}`), 0o600)
	o, err := parseFlags([]string{"--mcp-config", `{"mcpServers":{"a":{"command":"x"}}}`, file, "--strict-mcp-config", "-p", "hi"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	c := o.sessionConfig(0)
	var got struct {
		MCPServers map[string]struct{ Command string } `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(c["mcp_config"].(string)), &got); err != nil || len(got.MCPServers) != 2 || got.MCPServers["a"].Command != "z" {
		t.Fatalf("mcp_config = %v (%v)", c["mcp_config"], err)
	}
	if c["strict_mcp_config"] != "true" || c["mcp_non_interactive"] != "true" || c["entrypoint"] != "sdk-cli" || strings.Join(o.args, " ") != "hi" {
		t.Fatalf("strict = %v, args %q", c["strict_mcp_config"], o.args)
	}
	if o, _ := parseFlags([]string{"hi"}, io.Discard); o.sessionConfig(0)["mcp_non_interactive"] != nil || o.sessionConfig(0)["entrypoint"] != nil {
		t.Fatal("an interactive session is marked non-interactive")
	}
	for in, want := range map[string]string{
		"/nonexistent.json":  "MCP config file not found: /nonexistent.json",
		bad:                  "MCP config is not a valid JSON",
		`[1]`:                "Invalid input: expected object, received array",
		`{"a":1}`:            "mcpServers: Invalid input: expected record, received undefined",
		`{"mcpServers":"x"}`: "mcpServers: Invalid input: expected record, received string",
	} {
		_, err := parseFlags([]string{"--mcp-config", in}, io.Discard)
		if err == nil || err.Error() != "Error: Invalid MCP configuration:\n"+want {
			t.Errorf("--mcp-config %s: %v, want %q", in, err, want)
		}
	}
}

// CONF-49: Claude Code's validation errors of the launch options
// (study 2.1), each exit status 1.
func TestLaunchValidationErrors(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--setting-sources", "bogus"}, "Error processing --setting-sources: Invalid setting source: bogus. Valid options are: user, project, local"},
		{[]string{"--settings", "/nonexistent/x.json"}, "Error: Settings file not found: /nonexistent/x.json"},
		{[]string{"--settings", `{"model":}`}, "Error: Invalid JSON provided to --settings"},
		{[]string{"--permission-mode", "bogus"}, "error: option '--permission-mode <mode>' argument 'bogus' is invalid. Allowed choices are acceptEdits, auto, bypassPermissions, manual, dontAsk, plan."},
		{[]string{"--output-format", "bogus"}, "error: option '--output-format <format>' argument 'bogus' is invalid. Allowed choices are text, json, stream-json."},
		{[]string{"--input-format", "bogus"}, "error: option '--input-format <format>' argument 'bogus' is invalid. Allowed choices are text, stream-json."},
		{[]string{"--session-id", "notuuid"}, "Error: Invalid session ID. Must be a valid UUID."},
		{[]string{"--max-budget-usd", "abc"}, "error: option '--max-budget-usd <amount>' argument 'abc' is invalid. --max-budget-usd must be a number greater than 0"},
		{[]string{"--max-turns", "abc"}, "error: option '--max-turns <turns>' argument 'abc' is invalid. must be a number"},
		{[]string{"--tmux"}, "Error: --tmux requires --worktree"},
		{[]string{"-p", "--input-format", "stream-json"}, "Error: --input-format=stream-json requires output-format=stream-json."},
		{[]string{"-p", "--output-format", "stream-json"}, "Error: When using --print, --output-format=stream-json requires --verbose"},
		{[]string{"-p", "--include-partial-messages"}, "Error: --include-partial-messages requires --print and --output-format=stream-json."},
		{[]string{"--system-prompt-snapshot", "maybe"}, "error: option '--system-prompt-snapshot <on|off>' argument 'maybe' is invalid. Allowed choices are on, off."},
		{[]string{"--permission-prompts", "x"}, "error: option '--permission-prompts <target>' argument 'x' is invalid. Allowed choices are host, none."},
		{[]string{"--bg", "-p", "x"}, bgPrintConflict},
		{[]string{"--bogus"}, "error: unknown option '--bogus'"},
	} {
		_, err := parseFlags(c.args, io.Discard)
		if err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%q: %v, want %q", c.args, err, c.want)
		}
	}
	// Accepted: manual is the default mode's flag name; the hidden
	// options parse.
	for _, args := range [][]string{
		{"--permission-mode", "manual"}, {"--max-turns", "3"}, {"--system-prompt-file", "/dev/null"},
		{"--fork-session"}, {"-w", "x", "--tmux=classic"}, {"--enable-auto-mode"},
	} {
		if _, err := parseFlags(args, io.Discard); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
}

// CONF-50: Claude Code's removed words, used as a prompt whose output
// is no terminal, answer with Claude Code's notice. `config` is not one
// of them in sxh: it is a command (CFG-23, a marked difference from
// Claude Code, whose list has it), so it never is a prompt.
func TestRemovedWords(t *testing.T) {
	if _, removed := removedWords["config"]; removed {
		t.Error("config is a removed word: `sxh config` is a command (D22)")
	}
	if got, err := route([]string{"config", "list"}); err != nil || got != "sxh config" {
		t.Errorf("config list routes to %q (%v), want the config command", got, err)
	}
	for word, code := range map[string]int{"migrate-installer": 0, "login": 1, "help": 1, "code": 1} {
		o, err := parseFlags([]string{word, "list"}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		got, done := removedWord(o, false)
		if !done || got != code {
			t.Errorf("%s: %d %v, want %d", word, got, done, code)
		}
		if _, done := removedWord(o, true); done {
			t.Errorf("%s at a terminal: not a prompt", word)
		}
	}
	o, _ := parseFlags([]string{"-p", "login"}, io.Discard)
	if _, done := removedWord(o, false); done {
		t.Error("-p login is a prompt")
	}
}

// CONF-51: --bg prints Claude Code's lines.
func TestBackgroundedText(t *testing.T) {
	want := "backgrounded · 93132ea8\n" +
		"  sxh agents             list sessions\n" +
		"  sxh attach 93132ea8    open in this terminal\n" +
		"  sxh logs 93132ea8      show recent output\n" +
		"  sxh stop 93132ea8      stop this session\n"
	if got := backgroundedText("93132ea8"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if a := tmuxSteps(false, false, "calc_worktree-feat", "/w", "/bin/sxh", "ses", "C-a"); len(a) != 1 || strings.Join(a[0], " ") != "new-session -A -s calc_worktree-feat -c /w -- env SXH_TMUX_SESSION=calc_worktree-feat SXH_TMUX_PREFIX=C-a SXH_TMUX_PREFIX_CONFLICTS= /bin/sxh --resume ses" {
		t.Fatalf("tmux steps %q", a)
	}
	// Inside tmux, as Claude Code: a detached session, then switch-client;
	// an existing session is only switched to.
	if a := tmuxSteps(true, false, "n", "/w", "/bin/sxh", "ses", "C-b"); len(a) != 2 || strings.Join(a[0], " ") != "new-session -d -s n -c /w -- env SXH_TMUX_SESSION=n SXH_TMUX_PREFIX=C-b SXH_TMUX_PREFIX_CONFLICTS=1 /bin/sxh --resume ses" || strings.Join(a[1], " ") != "switch-client -t n" {
		t.Fatalf("tmux steps inside tmux %q", a)
	}
	if a := tmuxSteps(true, true, "n", "/w", "/bin/sxh", "ses", "C-b"); len(a) != 1 || a[0][0] != "switch-client" {
		t.Fatalf("tmux steps for an existing session %q", a)
	}
	// Claude Code's XWr: <repo>_<branch> with / . # replaced.
	if n := tmuxSessionName("/src/my.repo", "worktree-feat/x#1"); n != "my_repo_worktree-feat_x_1" {
		t.Fatalf("tmux session name %q", n)
	}
	// Claude Code's start notice inside the tmux session.
	env := map[string]string{"SXH_TMUX_SESSION": "calc_worktree-feat", "SXH_TMUX_PREFIX": "C-a"}
	get := func(k string) string { return env[k] }
	if n := tmuxSessionNotice(get); n != "tmux session: calc_worktree-feat · detach with C-a d" {
		t.Fatalf("notice %q", n)
	}
	env["SXH_TMUX_PREFIX"], env["SXH_TMUX_PREFIX_CONFLICTS"] = "C-b", "1"
	if n := tmuxSessionNotice(get); n != "tmux session: calc_worktree-feat · detach with C-b C-b d (press prefix twice - sxh uses C-b)" {
		t.Fatalf("notice %q", n)
	}
	if tmuxSessionNotice(func(string) string { return "" }) != "" {
		t.Fatal("a notice outside tmux")
	}
	if n := tmuxWorktreeName(); !regexp.MustCompile(`^(swift|bright|calm|keen|bold)-(fox|owl|elm|oak|ray)-[0-9a-z]{4}$`).MatchString(n) {
		t.Fatalf("worktree name %q", n)
	}
}

func usageEvent(turn, stop string, micro float64) state.Event {
	b, _ := json.Marshal(map[string]any{"turn_id": turn, "stop_reason": stop, "cost_micro_usd": micro})
	return state.Event{Envelope: events.Envelope{Type: "usage.recorded", Payload: b}}
}

// CONF-52: --max-turns and --max-budget-usd stop a print run.
func TestPrintLimits(t *testing.T) {
	ctx := context.Background()
	link := daemonlink.NewFake()
	r := headlessRun{maxTurns: 2, link: link}
	calls, cost := 0, 0.0
	if sub, _, _ := r.limitHit(ctx, usageEvent("t1", "tool_use", 0), "t1", false, &calls, &cost, nil); sub != "" {
		t.Fatal("stopped after one call")
	}
	if sub, _, _ := r.limitHit(ctx, usageEvent("other", "tool_use", 0), "t1", false, &calls, &cost, nil); sub != "" || calls != 1 {
		t.Fatal("another turn counted")
	}
	if sub, msg, reason := r.limitHit(ctx, usageEvent("t1", "tool_use", 0), "t1", false, &calls, &cost, nil); sub != "error_max_turns" || msg != "Error: Reached max turns (2)" || reason != "Reached maximum number of turns (2)" {
		t.Fatalf("max turns: %q %q %q", sub, msg, reason)
	}
	// OWN-122: with a daemon that announces its model requests, the
	// calls of the last allowed response run and the run stops at the
	// next request (Claude Code 2.1.358 writes them and their results);
	// the number is written as given.
	requesting := func(turn string) state.Event {
		return state.Event{Envelope: events.Envelope{Type: "model.requesting", Payload: []byte(`{"turn_id":"` + turn + `","iteration":2}`)}}
	}
	r = headlessRun{maxTurns: 2.5, link: link, caps: daemonlink.Capabilities{Features: map[string]bool{"model_requesting": true}}}
	calls = 0
	if sub, _, _ := r.limitHit(ctx, requesting("t1"), "t1", false, &calls, &cost, nil); sub != "" {
		t.Fatal("stopped at the first request")
	}
	if sub, _, _ := r.limitHit(ctx, usageEvent("t1", "tool_use", 0), "t1", false, &calls, &cost, nil); sub != "" {
		t.Fatal("stopped below the limit")
	}
	if sub, _, _ := r.limitHit(ctx, usageEvent("t1", "tool_use", 0), "t1", false, &calls, &cost, nil); sub != "" {
		t.Fatal("stopped before the tool calls ran")
	}
	if sub, _, _ := r.limitHit(ctx, requesting("other"), "t1", false, &calls, &cost, nil); sub != "" {
		t.Fatal("another turn's request counted")
	}
	if sub, msg, reason := r.limitHit(ctx, requesting("t1"), "t1", false, &calls, &cost, nil); sub != "error_max_turns" || msg != "Error: Reached max turns (2.5)" || reason != "Reached maximum number of turns (2.5)" {
		t.Fatalf("max turns at the next request: %q %q %q", sub, msg, reason)
	}
	// Claude Code stops the request whose number is above the limit:
	// with 1.5 the second one (parity run oddcli/max-turns-float).
	r = headlessRun{maxTurns: 1.5, link: link, caps: r.caps}
	calls = 0
	r.limitHit(ctx, usageEvent("t1", "tool_use", 0), "t1", false, &calls, &cost, nil)
	if _, msg, _ := r.limitHit(ctx, requesting("t1"), "t1", false, &calls, &cost, nil); msg != "Error: Reached max turns (1.5)" {
		t.Fatalf("max turns 1.5 at the second request: %q", msg)
	}
	// A daemon that applies the limit itself (turn_max_turns): the run
	// does not stop the turn at the next request, which could outrun the
	// stop; it ends with the turn the daemon ended.
	r = headlessRun{maxTurns: 1, link: link, caps: daemonlink.Capabilities{Features: map[string]bool{"model_requesting": true, "turn_max_turns": true}}}
	calls = 0
	r.limitHit(ctx, usageEvent("t1", "tool_use", 0), "t1", true, &calls, &cost, nil)
	if sub, _, _ := r.limitHit(ctx, requesting("t1"), "t1", true, &calls, &cost, nil); sub != "" {
		t.Fatal("the client stopped a turn the daemon limits")
	}
	if r.submitLimit() != 1 || (headlessRun{maxTurns: 1}).submitLimit() != 0 {
		t.Fatal("max_turns is sent to a daemon that applies it, and only to it")
	}
	ended := &state.Turn{Status: state.TurnCancelled, Error: "max_turns", Metadata: map[string]string{"max_turns": "1"}}
	if !endedAtLimit(ended) || endedAtLimit(&state.Turn{Status: state.TurnCancelled, Error: "cancelled", Metadata: ended.Metadata}) || endedAtLimit(nil) {
		t.Fatal("endedAtLimit")
	}
	r = headlessRun{maxTurns: -1, link: link, caps: daemonlink.Capabilities{Features: map[string]bool{"model_requesting": true}}}
	calls = 0
	r.limitHit(ctx, usageEvent("t1", "tool_use", 0), "t1", false, &calls, &cost, nil)
	if _, msg, _ := r.limitHit(ctx, requesting("t1"), "t1", false, &calls, &cost, nil); msg != "Error: Reached max turns (-1)" {
		t.Fatalf("negative max turns: %q", msg)
	}
	r = headlessRun{maxTurns: 2, link: link}
	calls = 0
	if sub, _, _ := r.limitHit(ctx, usageEvent("t1", "end_turn", 0), "t1", false, &calls, &cost, nil); sub != "" {
		t.Fatal("a final answer is not stopped")
	}
	r = headlessRun{maxBudget: 0.5, link: link}
	calls, cost = 0, 0
	if sub, msg, reason := r.limitHit(ctx, usageEvent("t1", "tool_use", 600000), "t1", false, &calls, &cost, nil); sub != "error_max_budget_usd" || msg != "Error: Exceeded USD budget (0.5)" || reason != "Reached maximum budget ($0.5)" {
		t.Fatalf("budget: %q %q %q", sub, msg, reason)
	}
	// HEAD-03: the budget counts the turn's subagents (session.usage
	// with children), not only the main loop's calls.
	spent := int64(700000)
	link.CallFn = func(method string, _, result any) error {
		if method != "session.usage" {
			return nil
		}
		b, _ := json.Marshal(client.SessionUsage{Totals: client.UsageTotals{CostMicroUSD: &spent, Priced: true, Requests: 3}})
		return json.Unmarshal(b, result)
	}
	calls, cost = 0, 0
	if sub, _, _ := r.limitHit(ctx, usageEvent("t1", "tool_use", 1000), "t1", false, &calls, &cost, nil); sub != "error_max_budget_usd" {
		t.Fatalf("budget with children: %q", sub)
	}
	done := state.Event{Envelope: events.Envelope{Type: "subagent.completed", Payload: []byte(`{"child_session_id":"c1"}`)}}
	if sub, _, _ := r.limitHit(ctx, done, "t1", false, &calls, &cost, nil); sub != "error_max_budget_usd" {
		t.Fatalf("budget at a subagent's end: %q", sub)
	}
}

// stream-json input: user messages, as Claude Code's SDK writes them.
func TestStreamJSONUserText(t *testing.T) {
	var m map[string]any
	_ = json.Unmarshal([]byte(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"a"},{"type":"image"},{"type":"text","text":"b"}]}}`), &m)
	if got := userText(m["message"]); got != "a\nb" {
		t.Fatalf("blocks: %q", got)
	}
	_ = json.Unmarshal([]byte(`{"type":"user","message":{"role":"user","content":" hi "}}`), &m)
	if got := userText(m["message"]); got != "hi" {
		t.Fatalf("string: %q", got)
	}
	var out bytes.Buffer
	r := headlessRun{out: &out, errw: io.Discard, sid: "s"}
	if code := r.runStream(context.Background(), strings.NewReader("{bad\n"), "", false, nil); code != exitError {
		t.Fatalf("bad line: %d", code)
	}
}

// CONF-58: --prefill and --prefill-b64 (base64url).
func TestPrefillFlags(t *testing.T) {
	o, err := parseFlags([]string{"--prefill-b64", "Zml4IHRoZSBwYXJzZXI_"}, io.Discard)
	if err != nil || o.prefill != "fix the parser?" {
		t.Fatalf("--prefill-b64: %q %v", o.prefill, err)
	}
	if o, _ := parseFlags([]string{"--prefill", "hi there"}, io.Discard); o.prefill != "hi there" {
		t.Fatalf("--prefill: %q", o.prefill)
	}
	if _, err := parseFlags([]string{"--prefill-b64", "!!"}, io.Discard); err == nil {
		t.Fatal("bad base64 accepted")
	}
}

// A model the organization restricts: Claude Code's notice, then the run
// goes on with the default model.
func TestRestrictedModelNotice(t *testing.T) {
	line := `Model "big" is restricted by your organization's settings. Using small instead.`
	if got, ok := restrictedModel(&daemonlink.RPCError{Code: -32602, Message: "Model 'big' is not available", Data: line}); !ok || got != line {
		t.Fatalf("restricted: %q %v", got, ok)
	}
	if _, ok := restrictedModel(&daemonlink.RPCError{Code: -32602, Message: "unknown model"}); ok {
		t.Fatal("another refusal taken for a restriction")
	}
}

func TestSubmitFailure(t *testing.T) {
	line := `sxh can't start: your organization allows only the models listed in "availableModels"`
	if got := submitFailure(&daemonlink.RPCError{Code: -32602, Message: line}); got != line {
		t.Fatalf("blocked default model: %q", got)
	}
	if got := submitFailure(errors.New("boom")); got != "sxh: submit: boom" {
		t.Fatalf("other failure: %q", got)
	}
}

// --managed-settings: a JSON object sent as session config
// managed_settings.
func TestManagedSettingsFlag(t *testing.T) {
	o, err := parseFlags([]string{"--managed-settings", `{"permissions":{"deny":["Bash"]}}`}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	c, err := o.settingsFlags.changes(true, func(string) string { return "" })
	if err != nil || string(c["managed_settings"].(json.RawMessage)) != `{"permissions":{"deny":["Bash"]}}` {
		t.Fatalf("changes %v %v", c, err)
	}
	if _, err := parseFlags([]string{"--managed-settings", `[1]`}, io.Discard); err == nil || err.Error() != "Error: Invalid JSON provided to --managed-settings" {
		t.Fatalf("bad JSON: %v", err)
	}
}

// CONF-157: the Claude Code options sxh now implements send their
// session configuration keys.
func TestImplementedFlagsConfig(t *testing.T) {
	dir := t.TempDir()
	agentsFile := filepath.Join(dir, "agents.json")
	if err := os.WriteFile(agentsFile, []byte(`{"rev":{"description":"d","prompt":"p"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	o, err := parseFlags([]string{"-p", "go",
		"--plan-mode-required", "--plan-mode-instructions", "1. read",
		"--append-subagent-system-prompt", "SUB",
		"--exclude-dynamic-system-prompt-sections",
		"--json-schema", `{"type":"object"}`,
		"--agents", agentsFile,
		"--plugin-dir", dir,
		"--permission-prompt-tool", "mcp__p__ask",
		"--system-prompt-snapshot", "on",
		"--project-config-root", dir,
		"--instruction-dirs", `["` + dir + `"]`,
		"--brief", "--advisor", "big-model",
		"--channels", "server:chat",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	c := o.sessionConfig(0)
	want := map[string]string{
		"plan_mode_required": "true", "plan_mode_instructions": "1. read",
		"subagent_append_system_prompt": "SUB", "exclude_dynamic_sections": "true",
		"json_schema": `{"type":"object"}`, "agents": `{"rev":{"description":"d","prompt":"p"}}`,
		"plugin_dirs": dir, "permission_prompt_tool": "mcp__p__ask", "system_prompt_snapshot": "on",
		"project_config_root": dir, "instruction_dirs": `["` + dir + `"]`,
		"brief": "true", "advisor_model": "big-model", "mcp_channels": "server:chat",
	}
	for k, v := range want {
		if got := fmt.Sprint(c[k]); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if _, err := parseFlags([]string{"-p", "go", "--json-schema", "{nope"}, io.Discard); err == nil {
		t.Error("a bad --json-schema was accepted")
	}
	if _, err := parseFlags([]string{"--agents", "[1]"}, io.Discard); err == nil {
		t.Error("a bad --agents was accepted")
	}
}

// CONF-158: the organization's version policy refuses the start and
// every command except update, install and doctor.
func TestVersionPolicyRefusal(t *testing.T) {
	old := versionPolicy
	versionPolicy = func() string {
		return "sxh 1.0.0 is older than the minimum version required by your organization (2.0.0)."
	}
	t.Cleanup(func() { versionPolicy = old })
	for cmd, refused := range map[string]bool{"": true, "mcp": true, "update": false, "install": false, "doctor": false} {
		if got := refuseVersion(cmd); got != refused {
			t.Errorf("%q: refused=%v", cmd, got)
		}
	}
	root := rootCommand()
	p, err := root.Parse([]string{"mcp", "list"})
	if err != nil {
		t.Fatal(err)
	}
	if got := topCommand(p); got != "mcp" {
		t.Errorf("topCommand = %q", got)
	}
}

// OWN-121: `sxh agents` is a launch: its version policy is the launch
// gate's (no check before anything else, which cost a child process at
// every start), and the refusal still comes first, alone, before the
// command's own errors and before any UI. Its --json listing and its
// help are plain commands.
func TestAgentsVersionPolicyGoesThroughTheGate(t *testing.T) {
	root := rootCommand()
	for line, want := range map[string]bool{"agents": true, "agents --cwd /x": true, "agents --json": false,
		"agents --help": false, "mcp list": false, "doctor": false} {
		p, err := root.Parse(strings.Fields(line))
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		if got := launchesUI(p); got != want {
			t.Errorf("launchesUI(%q) = %v, want %v", line, got, want)
		}
	}

	old := versionPolicy
	checks := 0
	versionPolicy = func() string {
		checks++
		return "sxh 1.0.0 is older than the minimum version required by your organization (2.0.0)."
	}
	t.Cleanup(func() { versionPolicy = old })
	f, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	oldErr := os.Stderr
	os.Stderr = f
	code := dispatch([]string{"agents", "--permission-mode", "nope"})
	os.Stderr = oldErr
	_ = f.Close()
	out, _ := os.ReadFile(f.Name())
	if code != exitError || checks != 1 {
		t.Fatalf("exit %d after %d checks, want %d after 1", code, checks, exitError)
	}
	if got := string(out); strings.Count(got, "older than the minimum version") != 1 || strings.Contains(got, "is invalid") {
		t.Fatalf("stderr %q, want the refusal alone", got)
	}
	if launchGate != nil {
		t.Fatal("the gate outlived its launch")
	}
}

// CONF-159: the deep-link launch options: --deep-link-cwd-b64 is the
// workspace, --deep-link-origin shows Claude Code's notice.
func TestDeepLinkOptions(t *testing.T) {
	dir := t.TempDir()
	o, err := parseFlags([]string{"--deep-link-origin", "--deep-link-cwd-b64", base64.RawURLEncoding.EncodeToString([]byte(dir)),
		"--deep-link-repo", "acme/app", "--deep-link-last-fetch", "1000", "--prefill", "fix it"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if code, done := o.launchFlags.before(o); done {
		t.Fatalf("before: %d", code)
	}
	if o.workspace != dir {
		t.Errorf("workspace = %q", o.workspace)
	}
	want := "This session was opened by an external deep link in " + tildePath(dir) +
		"\nResolved acme/app from local clones · last fetched "
	if n := o.launchFlags.deepLink; !strings.HasPrefix(n, want) || !strings.Contains(n, " — AGENTS.md and CLAUDE.md may be stale\nThe prompt below was supplied by the link — review carefully before pressing Enter.") {
		t.Errorf("notice:\n%s", n)
	}
	p, _ := rootCommand().Parse([]string{"--deep-link-origin"})
	if n := deepLinkNotice(p, dir, 1500, time.Now()); !strings.Contains(n, "The prompt below (1,500 chars) was supplied by the link — scroll to review") {
		t.Errorf("long prompt notice:\n%s", n)
	}
}

// CONF-157: with feature cli_permission_rules, --allowedTools and
// --disallowedTools (and --restricted's denials) are session config
// cli_permission_rules, Claude Code's command-line rule source, not
// flag settings; an older daemon gets them as flag settings.
func TestCLIPermissionRules(t *testing.T) {
	o, err := parseFlags([]string{"--allowedTools", "Read", "--disallowedTools", "Bash(git push *)", "--settings", `{"model":"m"}`}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	o.launchFlags.cliRules = true
	c, err := o.settingsFlags.changesWith(&o.launchFlags, true, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if got := string(c["cli_permission_rules"].(json.RawMessage)); got != `{"allow":["Read"],"deny":["Bash(git push *)"]}` {
		t.Errorf("cli_permission_rules = %s", got)
	}
	if s := string(c["settings"].(json.RawMessage)); strings.Contains(s, "permissions") {
		t.Errorf("rules left in the flag settings: %s", s)
	}
	o.launchFlags.cliRules = false
	c, _ = o.settingsFlags.changesWith(&o.launchFlags, true, func(string) string { return "" })
	if _, has := c["cli_permission_rules"]; has || !strings.Contains(string(c["settings"].(json.RawMessage)), `"deny":["Bash(git push *)"]`) {
		t.Errorf("older daemon: %v", c)
	}
}

// TestPluginDirRepeats: repeated --plugin-dir collects every folder, as
// Claude Code's commander collect does, and CLAUDE_CODE_PLUGIN_DIRS adds
// its folders after them (MOD-134).
func TestPluginDirRepeats(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CODE_PLUGIN_DIRS", c)
	o, err := parseFlags([]string{"-p", "go", "--plugin-dir", a, "--plugin-dir", b}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(o.sessionConfig(0)["plugin_dirs"])
	if want := strings.Join([]string{a, b, c}, "\n"); got != want {
		t.Fatalf("plugin_dirs = %q, want %q", got, want)
	}
}

// HEAD (knowledge 15:96): an invalid --mcp-config entry is left out and
// reported with Claude Code 2.1.346's type and message (live); the
// other servers load.
func TestMCPConfigSkipsInvalidEntries(t *testing.T) {
	cfg, skipped, err := mergeMCPConfigs([]string{`{"mcpServers":{
		"good":{"command":"true","args":[]},
		"badtype":{"type":"carrier-pigeon","url":"http://127.0.0.1:9/x"},
		"urlonly":{"url":"http://127.0.0.1:9/mcp"},
		"invalid":{"type":"stdio","command":42},
		"empty":{},
		"claude-in-chrome":{"command":"true"},
		"web":{"type":"http","url":"http://127.0.0.1:9/mcp"},
		"ide":{"command":"true"}}}`})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal([]byte(cfg), &doc) != nil || len(doc.MCPServers) != 3 || doc.MCPServers["good"] == nil || doc.MCPServers["ide"] == nil || doc.MCPServers["web"] == nil {
		t.Fatalf("kept servers: %s", cfg)
	}
	want := map[string]mcpSkip{
		"badtype":          {"badtype", "unknown_type", `Skipped — unknown MCP server type "carrier-pigeon" for server "badtype"`},
		"urlonly":          {"urlonly", "url_missing_type", `Skipped — MCP server "urlonly" has a "url" but no "type"; add "type": "http" (or "sse" / "ws") to this entry`},
		"invalid":          {"invalid", "invalid_config", `Skipped — invalid MCP server config for "invalid": command: expected string, received number`},
		"empty":            {"empty", "invalid_config", `Skipped — invalid MCP server config for "empty": command: expected string, received undefined`},
		"claude-in-chrome": {"claude-in-chrome", "reserved_name", `"claude-in-chrome" is a reserved MCP server name and was not loaded`},
	}
	if len(skipped) != len(want) {
		t.Fatalf("skipped: %+v", skipped)
	}
	for _, s := range skipped {
		if want[s.Name] != s {
			t.Errorf("got  %+v\nwant %+v", s, want[s.Name])
		}
	}
}

// TestPluginDirsPerson (OWN-120): plugin_dirs_person names the plugin
// directories of the command line only, never those of
// CLAUDE_CODE_PLUGIN_DIRS, and is not sent to a daemon without the
// feature nor when an SDK host drives the run.
func TestPluginDirsPerson(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CODE_PLUGIN_DIRS", c)
	parse := func(args ...string) *options {
		t.Helper()
		o, err := parseFlags(append([]string{"-p", "go", "--plugin-dir", a, "--plugin-dir-no-mcp", b}, args...), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	o := parse()
	if _, has := o.sessionConfig(0)["plugin_dirs_person"]; has {
		t.Error("sent to a daemon without the feature")
	}
	o.personFeature = true
	cfg := o.sessionConfig(0)
	if got, want := fmt.Sprint(cfg["plugin_dirs_person"]), a+"\n"+b; got != want {
		t.Errorf("plugin_dirs_person = %q, want %q", got, want)
	}
	if got, want := fmt.Sprint(cfg["plugin_dirs"]), a+"\n"+c; got != want {
		t.Errorf("plugin_dirs = %q, want %q", got, want)
	}
	for _, sdk := range [][]string{
		{"--input-format", "stream-json", "--output-format", "stream-json", "--verbose"},
		{"--permission-prompt-tool", "stdio"},
	} {
		h := parse(sdk...)
		h.personFeature = true
		if v, has := h.sessionConfig(0)["plugin_dirs_person"]; has {
			t.Errorf("%v: an SDK host's directories sent as a person's: %v", sdk, v)
		}
	}
	// Only the environment: nothing is the person's.
	e, err := parseFlags([]string{"-p", "go"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	e.personFeature = true
	if v, has := e.sessionConfig(0)["plugin_dirs_person"]; has {
		t.Errorf("directories of the environment sent as a person's: %v", v)
	}
}

// TestRestrictPersonalConfigKey (OWN-120): a shell that sets
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (or SXH_RESTRICT_PERSONAL_CONFIG)
// makes the session keep the restriction; nothing is sent without the
// variable, for a value that is not true, or to an older daemon.
func TestRestrictPersonalConfigKey(t *testing.T) {
	sent := func(feature bool) bool {
		t.Helper()
		o, err := parseFlags([]string{"-p", "go"}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		o.restrictFeature = feature
		v, has := o.sessionConfig(0)["restrict_personal_config"]
		return has && v == "true"
	}
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
	if sent(true) {
		t.Error("sent without the variable")
	}
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "0")
	if sent(true) {
		t.Error("sent for 0")
	}
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "1")
	if !sent(true) {
		t.Error("not sent for CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG=1")
	}
	if sent(false) {
		t.Error("sent to a daemon without the feature")
	}
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "true")
	if !sent(true) {
		t.Error("not sent for SXH_RESTRICT_PERSONAL_CONFIG=true")
	}
}

// TestPersonalConfigWords (OWN-120): CLAUDE_CODE_PERSONAL_CONFIG_FIX and
// CLAUDE_CODE_PERSONAL_HOOKS_OFF are read as Claude Code 2.1.337 reads
// them (`d6t`, `Z6d`) and go to the session only with the restriction.
func TestPersonalConfigWords(t *testing.T) {
	for in, want := range map[string]string{"": "", " none ": "", "0": "", "off": "", "Retry": "retry", "fix": "fix", "launch": "launch", "1": "host", "anything": "host"} {
		if got := personalHooksOff(in); got != want {
			t.Errorf("personalHooksOff(%q) = %q, want %q", in, got, want)
		}
	}
	if got := personalConfigFix("  Ask the help desk.  "); got != "Ask the help desk." {
		t.Errorf("fix = %q", got)
	}
	if personalConfigFix(strings.Repeat("x", 301)) != "" || personalConfigFix("two\nlines") != "" {
		t.Error("an unusable fix text was kept")
	}
	keys := func() map[string]any {
		t.Helper()
		o, err := parseFlags([]string{"-p", "go"}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		o.restrictFeature = true
		return o.sessionConfig(0)
	}
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("CLAUDE_CODE_PERSONAL_CONFIG_FIX", "Ask the help desk.")
	t.Setenv("CLAUDE_CODE_PERSONAL_HOOKS_OFF", "retry")
	if c := keys(); c["personal_config_fix"] != nil || c["personal_hooks_off"] != nil {
		t.Errorf("sent without the restriction: %v", c)
	}
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "1")
	if c := keys(); c["personal_config_fix"] != "Ask the help desk." || c["personal_hooks_off"] != "retry" {
		t.Errorf("with the restriction: %v %v", c["personal_config_fix"], c["personal_hooks_off"])
	}
}

// OWN-120: --proactivity <level> is the session config
// proactivity_level; where levels are off (CLAUDE_CODE_DISABLE_PROACTIVITY,
// bare mode) no level is sent, and ask with no permission mode on the
// command line starts in manual mode with Claude Code's notice.
func TestProactivityFlag(t *testing.T) {
	parse := func(args ...string) *options {
		t.Helper()
		o, err := parseFlags(append(args, "hi"), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if code, done := o.launchFlags.before(o); done {
			t.Fatalf("before: %d", code)
		}
		return o
	}
	o := parse("--proactivity", "proactive")
	if got := o.sessionConfig(0)["proactivity_level"]; got != "proactive" || o.needs()["--proactivity"] != "proactivity_level" || o.permMode != "" || len(launchNotices(o)) != 0 {
		t.Fatalf("config %v, needs %v, mode %q", got, o.needs(), o.permMode)
	}
	if _, err := parseFlags([]string{"--proactivity", "eager", "hi"}, io.Discard); err == nil {
		t.Fatal("an unknown level was accepted")
	}
	t.Setenv("CLAUDE_CODE_DISABLE_PROACTIVITY", "1")
	o = parse("--proactivity", "ask")
	if n := launchNotices(o); o.sessionConfig(0)["proactivity_level"] != nil || o.permMode != "default" || len(n) != 1 || n[0] != "--proactivity ask isn't available here · Started in manual mode" {
		t.Fatalf("levels off: config %v, mode %q, notices %q", o.sessionConfig(0)["proactivity_level"], o.permMode, n)
	}
	o = parse("--proactivity", "ask", "--permission-mode", "acceptEdits")
	if o.permMode != "acceptEdits" || len(launchNotices(o)) != 0 {
		t.Fatalf("a mode on the command line: mode %q, notices %q", o.permMode, launchNotices(o))
	}
	o = parse("--proactivity", "proactive")
	if o.sessionConfig(0)["proactivity_level"] != nil || o.permMode != "" || len(launchNotices(o)) != 0 {
		t.Fatalf("proactive with levels off: mode %q", o.permMode)
	}
}

// OWN-122: --betas lets through the betas Claude Code supports and
// warns of the others (2.1.358, live, parity run oddcli/betas); a
// --settings value that does not validate and a rule of --allowedTools
// that is not one are warnings (oddcli/settings-bad-type, allowed-bad).
func TestLaunchWarnings358(t *testing.T) {
	var errw bytes.Buffer
	if got := allowedBetas([]string{"foo-2025-01-01", "context-1m-2025-08-07"}, &errw); len(got) != 1 || got[0] != "context-1m-2025-08-07" {
		t.Errorf("betas kept: %v", got)
	}
	if want := "Warning: Beta header 'foo-2025-01-01' is not allowed. Only the following betas are supported: context-1m-2025-08-07\n"; errw.String() != want {
		t.Errorf("betas warning: %q", errw.String())
	}
	errw.Reset()
	refused := &daemonlink.RPCError{Method: "session.configure", Code: -32602, Message: "invalid params",
		Data: "settings: session settings (--settings):1:16: model: Expected string, but received number\nsettings: session settings (--settings):1:41: permissions.allow: Expected array, but received string"}
	if !invalidSettings(refused) {
		t.Fatal("a refusal of the settings")
	}
	settingsNotLoaded(&errw, `{"permissions":{"allow":"Bash"},"model":3}`, refused)
	want := "These settings did not load, so nothing in them is in effect, including hooks, permission rules and sandbox settings, though environment variables they already set can stay:\n" +
		"  --settings (inline JSON) (permissions.allow): Expected array, but received string\n" +
		"  --settings (inline JSON) (model): Expected string, but received number\n" +
		"Fix each problem listed, then start sxh again. For settings sent with applyFlagSettings, shown as SDK inline settings, send them again instead.\n"
	if errw.String() != want {
		t.Errorf("settings lines:\n%s", errw.String())
	}
	errw.Reset()
	rule, ok := badCLIRule(&daemonlink.RPCError{Method: "session.configure", Code: -32602, Message: "invalid params", Data: `cli_permission_rules: "Bash(echo": unbalanced`})
	f := launchFlags{allowedTools: []string{"Read", "Bash(echo", "Edit("}, disallowedTools: []string{"Edit(", "(ls)", "NoSuch", "Bash(ls)", "mcp__x"}}
	deny := append([]string(nil), f.disallowedTools...)
	if !ok || rule != "Bash(echo" || !f.dropCLIRule(rule) || len(f.allowedTools) != 2 || f.dropCLIRule(rule) {
		t.Fatalf("rule %q %v, left %v", rule, ok, f.allowedTools)
	}
	// "Edit(" is in both lists: one refusal takes it from one list.
	for _, r := range []string{"Edit(", "Edit(", "(ls)"} {
		if !f.dropCLIRule(r) {
			t.Fatalf("%q was not dropped", r)
		}
	}
	// The rules of the settings files come first: deny, then ask; an
	// allow rule, a known tool and a rule of another source draw none
	// (third round, live: user settings under -p with text output).
	fromSettings := unknownToolLines([]settingsRule{
		{Source: "settings", Effect: "ask", Rule: "Zed"}, {Source: "settings", Effect: "allow", Rule: "Nope"},
		{Source: "settings", Effect: "deny", Rule: "LS"}, {Source: "settings", Effect: "deny", Rule: "Read"},
		{Source: "settings", Effect: "deny", Rule: "mcp__x"}, {Source: "session", Effect: "deny", Rule: "Other"},
	})
	// json and stream-json output: no line at all.
	quiet := launchFlags{nonInteractive: true, outputFormat: formatJSON, droppedAllow: []string{"Bash(echo"}}
	quiet.warnCLIRules(&errw, []string{"NoSuch"}, fromSettings, false)
	if errw.Len() != 0 || quiet.droppedAllow != nil {
		t.Errorf("json output: %q", errw.String())
	}
	// Except for a --disallowedTools rule sxh could not read: it is not
	// applied, so the lost guard is told in every output format (the
	// typo hints and the --allowedTools line stay for text output).
	for _, format := range []string{formatJSON, formatStreamJSON} {
		errw.Reset()
		guard := launchFlags{nonInteractive: true, outputFormat: format, droppedAllow: []string{"Bash(echo"}, droppedDeny: []string{"Edit("}}
		guard.warnCLIRules(&errw, []string{"NoSuch", "Edit("}, fromSettings, false)
		got := errw.String()
		if !strings.HasPrefix(got, `--disallowedTools: "Edit(" doesn't look like a complete rule, so a tool you meant to block may still run.`) ||
			strings.Count(got, "\n") != 1 || strings.Contains(got, "matches no known tool") || strings.Contains(got, "--allowedTools") || guard.droppedDeny != nil {
			t.Errorf("%s output with a deny rule that is not applied: %q", format, got)
		}
	}
	errw.Reset()
	f.nonInteractive, f.outputFormat = true, formatText
	// With the daemon's list at hand the command line's accepted rules
	// are in it: only the refused ones are told from the flag.
	listed := launchFlags{nonInteractive: true, outputFormat: formatText, droppedDeny: []string{"Edit("}}
	listed.warnCLIRules(&errw, []string{"NoSuch", "Edit("}, []string{"Permission deny rule \"NoSuch\" matches no known tool — check for typos."}, true)
	if got := errw.String(); strings.Count(got, `"NoSuch" matches no known tool`) != 1 || !strings.Contains(got, `Permission deny rule "Edit(" matches`) {
		t.Errorf("listed rules: %q", got)
	}
	errw.Reset()
	f.warnCLIRules(&errw, deny, fromSettings, false)
	const tail = ` A rule looks like Bash or Bash(git *). Check for a missing ")", a space before "(", or text after ")". If a ")" belongs inside your rule, the list may have split there and the quoted text is only part of it: move the whole rule to permissions.`
	want = "Permission deny rule \"LS\" matches no known tool — check for typos.\n" +
		"Permission ask rule \"Zed\" matches no known tool — check for typos.\n" +
		"Permission deny rule \"Edit(\" matches no known tool — check for typos.\n" +
		"Permission deny rule \"(ls)\" matches no known tool — check for typos.\n" +
		"Permission deny rule \"NoSuch\" matches no known tool — check for typos.\n" +
		`--allowedTools: "Bash(echo" doesn't look like a complete rule, so this list may allow more or less than you meant.` + tail + "allow in settings this session reads. This list has 1 more like it.\n" +
		`--disallowedTools: "Edit(" doesn't look like a complete rule, so a tool you meant to block may still run.` + tail + "deny in settings this session reads. This list has 1 more like it.\n"
	if errw.String() != want {
		t.Errorf("rule warnings:\n%s\nwant\n%s", errw.String(), want)
	}
}

// OWN-122: --effort reads its level in any case (Claude Code 2.1.358,
// live, oddcli2/effort-upper); an unknown level is still a warning.
func TestEffortLevelInAnyCase(t *testing.T) {
	var buf bytes.Buffer
	old := effortWarnings
	effortWarnings = &buf
	defer func() { effortWarnings = old }()
	if err := effortArg("HIGH"); err != nil || buf.Len() != 0 {
		t.Fatalf("HIGH: %v %q", err, buf.String())
	}
	if effortLevel("XHigh") != "xhigh" {
		t.Fatal("effortLevel")
	}
	_ = effortArg("huge")
	if !strings.Contains(buf.String(), "Unknown --effort value 'huge'") {
		t.Fatalf("huge: %q", buf.String())
	}
}

// TestMCPConfigKeepsTheWrittenOrder: the --mcp-config servers reach the
// daemon in the order they are written, a later value's after an earlier
// one's (Claude Code 2.1.358 lists them so in init; live, case in1).
func TestMCPConfigKeepsTheWrittenOrder(t *testing.T) {
	cfg, _, err := mergeMCPConfigs([]string{
		`{"mcpServers":{"zd":{"command":"true"},"ad":{"command":"true"},"empty":{}}}`,
		`{"mcpServers":{"md":{"command":"true"},"zd":{"command":"false"}}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"mcpServers":{"zd":{"command":"false"},"ad":{"command":"true"},"md":{"command":"true"}}}`; cfg != want {
		t.Fatalf("merged = %s", cfg)
	}
}

// OWN-122: the thinking display follows the output: "updates" where the
// output prints the messages (stream-json, and json with --verbose:
// Claude Code 2.1.358, live, parity run oddcli/verbose-json).
func TestThinkingDisplayOfVerboseJSON(t *testing.T) {
	for args, want := range map[string]any{
		"-p --output-format json --verbose hi":        "updates",
		"-p --output-format stream-json --verbose hi": "updates",
		"-p --output-format json hi":                  nil,
		"-p --verbose hi":                             nil,
	} {
		o, err := parseFlags(strings.Fields(args), io.Discard)
		if err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		if got := o.sessionConfig(0)["thinking_display"]; got != want {
			t.Errorf("%s: thinking_display %v, want %v", args, got, want)
		}
	}
}

// OWN-122: with json output a --settings value that did not load is not
// mentioned (Claude Code 2.1.358, live), unless what was lost guards
// something: sandbox settings, deny or ask rules.
func TestQuietSettingsUnlessTheyGuard(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(file, []byte(`{"cleanupPeriodDays":"x","permissions":{"deny":["Bash"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for value, want := range map[string]bool{
		`{"cleanupPeriodDays":"x"}`:                              false,
		`{"model":3,"permissions":{"allow":["Bash"],"deny":[]}}`: false,
		`{"model":3,"permissions":{"deny":["Bash"]}}`:            true,
		`{"model":3,"permissions":{"ask":"Bash"}}`:               true,
		`{"model":3,"permissions":["x"]}`:                        true,
		`{"model":3,"sandbox":{"enabled":true}}`:                 true,
		file:                                                     true,
		filepath.Join(filepath.Dir(file), "missing.json"):        true,
	} {
		if got := guardsSomething(value); got != want {
			t.Errorf("%s: %v", value, got)
		}
	}
	for args, want := range map[string]bool{
		"-p hi": false, "-p --output-format json hi": true, "-p --output-format stream-json --verbose hi": true, "hi": false,
	} {
		o, err := parseFlags(strings.Fields(args), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if got := o.launchFlags.quietOutput(); got != want {
			t.Errorf("%s: quiet %v", args, got)
		}
	}
}
