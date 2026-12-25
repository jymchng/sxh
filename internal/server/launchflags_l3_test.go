package server_test

// L3 tests of the session configuration behind Claude Code's
// --system-prompt, --append-system-prompt, --tools and --disallowedTools
// (features system_prompt_flags and session_tools, CONF-53, CONF-54).

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

func TestLaunchFlagSessionConfig(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	set := func(kv map[string]any) {
		t.Helper()
		kv["session_id"] = sid
		if err := c.Do(ctx, "session.configure", kv, nil); err != nil {
			t.Fatalf("configure %v: %v", kv, err)
		}
	}
	// The keys are changed between the turns below: without the snapshot
	// (on by default) every request renders the prompt from them.
	set(map[string]any{"system_prompt_snapshot": "off"})
	set(map[string]any{"system_prompt": "You are a pirate.", "system_prompt_replace": "true",
		"append_system_prompt": "Always end with ARRR.", "tools": "Read,Bash", "disallowed_tools": "Bash", "betas": "beta-one,beta-two", "thinking_display": "omitted"})
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: "hello", Steps: []fakeStep{{Text: []string{"ahoy"}}}}}})
	tr, err := c.TurnSubmitWith(ctx, sid, "hello", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	reqs := d.Fake().Requests()
	req := reqs[len(reqs)-1]
	if !strings.HasPrefix(req.System, "You are sxh, a CLI for Claude.\nYou are a pirate.\n") || strings.Contains(req.System, "You are sxh, an autonomous coding agent.") {
		t.Fatalf("system prompt does not start with the replacement:\n%s", req.System)
	}
	if !strings.HasSuffix(strings.TrimSpace(req.System), "Always end with ARRR.") {
		t.Fatalf("appended text is not last:\n%s", req.System)
	}
	if strings.Join(req.Betas, ",") != "beta-one,beta-two" || req.ThinkingDisplay != "omitted" {
		t.Fatalf("betas = %v", req.Betas)
	}
	var names []string
	for _, tl := range req.Tools {
		if !strings.HasPrefix(tl.Name, "mcp__") {
			names = append(names, tl.Name)
		}
	}
	// Read is offered; Bash is denied.
	joined := " " + strings.Join(names, " ") + " "
	if !strings.Contains(joined, " Read ") || strings.Contains(joined, "shell") || strings.Contains(joined, "Write") || strings.Contains(joined, "Edit") {
		t.Fatalf("offered built-in tools %v, want the Read tools only", names)
	}
	// tools.list with the session lists what the session is offered
	// (print mode's system/init); without it, the whole catalogue.
	var tl struct {
		Tools []struct{ Name string } `json:"tools"`
	}
	if err := c.Do(ctx, "tools.list", map[string]any{"session_id": sid}, &tl); err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, x := range tl.Tools {
		listed[x.Name] = true
	}
	if !listed["Read"] || listed["Bash"] || listed["Write"] {
		t.Fatalf("tools.list for the session: %v", tl.Tools)
	}
	if err := c.Do(ctx, "tools.list", map[string]any{}, &tl); err != nil || len(tl.Tools) <= len(listed) {
		t.Fatalf("tools.list without a session: %d tools, %v", len(tl.Tools), err)
	}
	// none: no built-in tool; bad values are refused.
	set(map[string]any{"tools": "none", "disallowed_tools": "", "system_prompt_replace": "false"})
	tr, _ = c.TurnSubmitWith(ctx, sid, "hello", client.SubmitOptions{})
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	reqs = d.Fake().Requests()
	req = reqs[len(reqs)-1]
	for _, tl := range req.Tools {
		if !strings.HasPrefix(tl.Name, "mcp__") {
			t.Fatalf("tools none still offers %s", tl.Name)
		}
	}
	// Without replace the base prompt (identity, static part) comes first
	// and the session's text opens the session's part.
	if !strings.HasPrefix(req.System, "You are sxh") || !strings.Contains(req.System, "\nYou are a pirate.\n") {
		t.Fatalf("without replace the base instructions follow:\n%s", req.System)
	}
	for _, bad := range []map[string]any{{"system_prompt_replace": "yes"}, {"tools": "a\nb"}, {"betas": "a b;c"}, {"thinking_display": "full"}} {
		bad["session_id"] = sid
		if err := c.Do(ctx, "session.configure", bad, nil); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

// CONF-59: --ignore-persisted-trust (session config
// ignore_persisted_trust) reads a trusted folder's settings as a session
// that cannot show a trust dialog: the project's permissions.allow is
// dropped.
func TestIgnorePersistedTrust(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(filepath.Join(ws, ".sxh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".sxh", "settings.json"), []byte(`{"permissions":{"allow":["Bash(echo:*)"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WorkspaceTrustSet(ctx, ws, true); err != nil {
		t.Fatal(err)
	}
	sid := newSession(t, c, ws, "approver")
	allow := func() string {
		s, err := c.SettingsGet(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		e := s.Entry("permissions.allow")
		if e == nil {
			return ""
		}
		b, _ := json.Marshal(e.Value)
		return string(b)
	}
	if got := allow(); !strings.Contains(got, "Bash(echo:*)") {
		t.Fatalf("trusted folder: permissions.allow = %s", got)
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "ignore_persisted_trust": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // the selection cache
	if got := allow(); strings.Contains(got, "Bash(echo:*)") {
		t.Fatalf("with ignore_persisted_trust: permissions.allow = %s", got)
	}
}

// CONF-142: --plan-mode-instructions replaces the plan-mode workflow
// (the read-only preamble and the ExitPlanMode footer stay);
// --plan-mode-required keeps the session in plan mode until a plan is
// approved.
func TestPlanModeFlags(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "approver")
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": "plan",
		"plan_mode_required": "true", "plan_mode_instructions": "1. Write the test first.\n2. Then the plan."}, nil); err != nil {
		t.Fatal(err)
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: "hello", Steps: []fakeStep{{Text: []string{"ok"}}}}}})
	tr, err := c.TurnSubmitWith(ctx, sid, "hello", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	reqs := d.Fake().Requests()
	sys := requestText(reqs[len(reqs)-1]) // the plan-mode reminder is in the conversation
	for _, want := range []string{"Plan mode is active.", "1. Write the test first.", "### Call ExitPlanMode"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("request lacks %q:\n%s", want, sys)
		}
	}
	if strings.Contains(sys, "### Phase 4") {
		t.Fatalf("the default workflow is still there:\n%s", sys)
	}
	err = c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": "default"}, nil)
	if err == nil || !strings.Contains(err.Error(), "plan mode is required") {
		t.Fatalf("leaving required plan mode: %v", err)
	}
}

// CONF-140: --exclude-dynamic-system-prompt-sections moves the
// workspace root out of the system prompt into the first user message.
func TestExcludeDynamicSections(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("PROJECT-RULE-MARKER: use tabs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WorkspaceTrustSet(ctx, ws, true); err != nil {
		t.Fatal(err)
	}
	sid := newSession(t, c, ws, "controller")
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "exclude_dynamic_sections": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: "hello", Steps: []fakeStep{{Text: []string{"ok"}}}}}})
	tr, err := c.TurnSubmitWith(ctx, sid, "hello", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	reqs := d.Fake().Requests()
	last := reqs[len(reqs)-1]
	// The instruction files (per-user, per-folder sections) leave the
	// system prompt for the first user message; the workspace root is
	// never in it (the environment notice carries it).
	if strings.Contains(last.System, "Workspace root:") || strings.Contains(last.System, "PROJECT-RULE-MARKER") {
		t.Fatalf("system prompt keeps a dynamic section:\n%s", last.System)
	}
	if first := last.Messages[0].Text(); !strings.Contains(first, "PROJECT-RULE-MARKER") || !strings.Contains(first, "hello") {
		t.Fatalf("first user message: %q", first)
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "exclude_dynamic_sections": "maybe"}, nil); err == nil {
		t.Fatal("a bad value was accepted")
	}
}

// CONF-145: --json-schema (session config json_schema) offers the
// StructuredOutput tool with that schema; a turn that ends without it
// gets Claude Code's reminder, an input that does not match the schema
// is an error result, and the valid input is the result's data.
func TestStructuredOutput(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	schema := `{"type":"object","properties":{"answer":{"type":"integer"}},"required":["answer"]}`
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "json_schema": schema}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "json_schema": "{nope"}, nil); err == nil {
		t.Fatal("bad schema accepted")
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: "^compute$", Steps: []fakeStep{
		{Text: []string{"the answer is 42"}},
	}}, {Match: "MUST call the StructuredOutput", Steps: []fakeStep{
		{ToolCalls: []fake.ToolCall{{ID: "s1", Name: "StructuredOutput", Args: json.RawMessage(`{"answer":"forty-two"}`)}}},
		{ToolCalls: []fake.ToolCall{{ID: "s2", Name: "StructuredOutput", Args: json.RawMessage(`{"answer":42}`)}}},
		{Text: []string{"done"}},
	}}}})
	tr, err := c.TurnSubmitWith(ctx, sid, "compute", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	reqs := d.Fake().Requests()
	// The accepted call ends the turn (Claude Code 2.1.354).
	if len(reqs) != 3 {
		for _, r := range reqs {
			t.Logf("--- %d msgs, sys %.40q, last %.200q", len(r.Messages), r.System, r.Messages[len(r.Messages)-1].Text())
		}
		t.Fatalf("%d model calls", len(reqs))
	}
	var tool *providers.ToolDef
	for i := range reqs[0].Tools {
		if reqs[0].Tools[i].Name == "StructuredOutput" {
			tool = &reqs[0].Tools[i]
		}
	}
	if tool == nil || !strings.Contains(string(tool.InputSchema), `"required":["answer"]`) {
		t.Fatalf("StructuredOutput tool: %+v", tool)
	}
	all := ""
	for _, m := range reqs[2].Messages {
		all += m.Text() + "\n"
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok {
				all += r.Content + "\n"
			}
		}
	}
	for _, want := range []string{"You MUST call the StructuredOutput tool to complete this request.", "must be integer"} {
		if !strings.Contains(all, want) {
			t.Fatalf("conversation lacks %q:\n%s", want, all)
		}
	}
}

// CONF-151: --system-prompt-snapshot on (session config
// system_prompt_snapshot) records the first request's system prompt and
// sends it as is afterwards, though the prompt would change.
func TestSystemPromptSnapshot(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "admin")
	set := func(kv map[string]any) {
		kv["session_id"] = sid
		if err := c.Do(ctx, "session.configure", kv, nil); err != nil {
			t.Fatal(err)
		}
	}
	set(map[string]any{"system_prompt_snapshot": "on", "append_system_prompt": "FIRST-APPEND"})
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: ".", Steps: []fakeStep{{Text: []string{"ok"}}}}}})
	for i, in := range []string{"one", "two"} {
		if i == 1 {
			set(map[string]any{"append_system_prompt": "SECOND-APPEND"})
		}
		tr, err := c.TurnSubmitWith(ctx, sid, in, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		waitTurn(t, d, sid, tr.ID, "COMPLETED")
	}
	reqs := d.Fake().Requests()
	last := reqs[len(reqs)-1].System
	if !strings.Contains(last, "FIRST-APPEND") || strings.Contains(last, "SECOND-APPEND") || last != reqs[0].System {
		t.Fatalf("the recorded prompt was not reused:\n%s", last)
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "system_prompt_snapshot": "yes"}, nil); err == nil {
		t.Fatal("a bad value was accepted")
	}
	// The record goes with the session.
	record := filepath.Join(d.Dir, "system-prompts", sid+".json")
	if _, err := os.Stat(record); err != nil {
		t.Fatalf("no record: %v", err)
	}
	if err := c.Do(ctx, "session.archive", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, "session.delete", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatalf("the record outlived its session: %v", err)
	}
}

// Claude Code 2.1.339 records the system prompt by default ("on (the
// default, except under --bare ...)"): without the key the first
// request's prompt is reused, "off" and bare mode render it fresh; the
// auto mode notice is a message, not a section.
func TestSystemPromptSnapshotDefault(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: ".", Steps: []fakeStep{{Text: []string{"ok"}}}}}})
	run := func(cfg map[string]any, between func(sid string)) (first, last string) {
		t.Helper()
		sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "admin")
		set := func(kv map[string]any) {
			kv["session_id"] = sid
			if err := c.Do(ctx, "session.configure", kv, nil); err != nil {
				t.Fatal(err)
			}
		}
		cfg["append_system_prompt"] = "FIRST-APPEND"
		set(cfg)
		before := len(d.Fake().Requests())
		for i, in := range []string{"one", "two"} {
			if i == 1 {
				set(map[string]any{"append_system_prompt": "SECOND-APPEND"})
				if between != nil {
					between(sid)
				}
			}
			tr, err := c.TurnSubmitWith(ctx, sid, in, client.SubmitOptions{})
			if err != nil {
				t.Fatal(err)
			}
			waitTurn(t, d, sid, tr.ID, "COMPLETED")
		}
		reqs := d.Fake().Requests()[before:]
		return reqs[0].System, reqs[len(reqs)-1].System
	}
	// Default: recorded.
	first, last := run(map[string]any{}, nil)
	if !strings.Contains(first, "FIRST-APPEND") || last != first {
		t.Fatalf("default: the recorded prompt was not reused:\n%s", last)
	}
	// off: rendered fresh.
	if _, last := run(map[string]any{"system_prompt_snapshot": "off"}, nil); !strings.Contains(last, "SECOND-APPEND") {
		t.Fatalf("off: the prompt was not rendered again:\n%s", last)
	}
	// Bare mode: off by default, on when asked.
	if _, last := run(map[string]any{"reduced_mode": "bare"}, nil); !strings.Contains(last, "SECOND-APPEND") {
		t.Fatalf("bare: the prompt was not rendered again:\n%s", last)
	}
	if first, last := run(map[string]any{"reduced_mode": "bare", "system_prompt_snapshot": "on"}, nil); last != first {
		t.Fatalf("bare with on: the recorded prompt was not reused:\n%s", last)
	}
	// Auto mode is no longer a system-prompt section (owner decision
	// 2026-12-17, harness a-auto-mode-reminder): the recorded prompt is
	// reused across the switch, and Claude Code 2.1.351's notice goes
	// into the conversation on entering, its exit notice on leaving.
	toAuto := func(sid string) {
		if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": "auto"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	lastText := func() string {
		reqs := d.Fake().Requests()
		var b strings.Builder
		for _, m := range reqs[len(reqs)-1].Messages {
			b.WriteString(m.Text())
			b.WriteString("\n")
		}
		return b.String()
	}
	first, last = run(map[string]any{}, toAuto)
	if first != last || strings.Contains(last, "Auto mode is active") || !strings.Contains(lastText(), application.AutoModeNoticeFor("", true, true, true)) {
		t.Fatalf("entering auto mode:\nfirst: %s\nlast: %s\nmessages: %s", first, last, lastText())
	}
	fromAuto := func(sid string) {
		if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": "default"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	first, last = run(map[string]any{"permission_mode": "auto"}, fromAuto)
	if first != last || !strings.Contains(lastText(), application.AutoModeNoticeFor("", true, true, true)) || !strings.Contains(lastText(), application.AutoModeExitNotice) {
		t.Fatalf("leaving auto mode:\nfirst: %s\nlast: %s\nmessages: %s", first, last, lastText())
	}
}

// CONF-152: --project-config-root reads the project instruction files
// (and the other project configuration) from another directory, and
// --instruction-dirs adds the instruction files of more directories.
func TestProjectConfigFlags(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	root, extra := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	for p, body := range map[string]string{
		filepath.Join(ws, "AGENTS.md"):    "WORKSPACE-INSTRUCTIONS\n",
		filepath.Join(root, "AGENTS.md"):  "CONFIG-ROOT-INSTRUCTIONS\n",
		filepath.Join(extra, "CLAUDE.md"): "EXTRA-DIR-INSTRUCTIONS\n",
	} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sid := newSession(t, c, ws, "controller")
	dirs, _ := json.Marshal([]string{extra})
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "project_config_root": root, "instruction_dirs": string(dirs)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "instruction_dirs": "not json"}, nil); err == nil {
		t.Fatal("bad instruction_dirs accepted")
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: ".", Steps: []fakeStep{{Text: []string{"ok"}}}}}})
	tr, err := c.TurnSubmitWith(ctx, sid, "hi", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	sys := requestText(d.Fake().Requests()[0])
	if !strings.Contains(sys, "CONFIG-ROOT-INSTRUCTIONS") || !strings.Contains(sys, "EXTRA-DIR-INSTRUCTIONS") || strings.Contains(sys, "WORKSPACE-INSTRUCTIONS") {
		t.Fatalf("system prompt:\n%s", sys)
	}
}

// CONF-153: --brief (session config brief) offers SendUserMessage and
// says so in the system prompt; --advisor (advisor_model) offers
// Advisor, which asks that model about the transcript.
func TestBriefAndAdvisor(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "brief": "true", "advisor_model": "sxh-fake-1"}, nil); err != nil {
		t.Fatal(err)
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{
		{Match: "^work$", Steps: []fakeStep{
			{ToolCalls: []fake.ToolCall{{ID: "a1", Name: "Advisor", Args: json.RawMessage(`{"question":"is this right?"}`)}}},
			{ToolCalls: []fake.ToolCall{{ID: "m1", Name: "SendUserMessage", Args: json.RawMessage(`{"message":"All done."}`)}}},
			{Text: []string{"ok"}},
		}},
		{MatchSystem: "advisor of an autonomous coding agent", Steps: []fakeStep{{Text: []string{"ADVICE: test first"}}}},
	}})
	tr, err := c.TurnSubmitWith(ctx, sid, "work", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	reqs := d.Fake().Requests()
	first := reqs[0]
	names := map[string]bool{}
	for _, tl := range first.Tools {
		names[tl.Name] = true
	}
	if !names["SendUserMessage"] || !names["Advisor"] || !strings.Contains(first.System, "Brief mode is on") {
		t.Fatalf("tools %v", names)
	}
	var advisor, after string
	for _, r := range reqs {
		if strings.Contains(r.System, "advisor of an autonomous") {
			advisor = r.Messages[0].Text()
		}
	}
	last := reqs[len(reqs)-1]
	for _, m := range last.Messages {
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok {
				after += r.Content + "\n"
			}
		}
	}
	if !strings.Contains(advisor, "work") || !strings.Contains(advisor, "is this right?") {
		t.Fatalf("advisor input: %q", advisor)
	}
	if !strings.Contains(after, "ADVICE: test first") || !strings.Contains(after, "Message delivered to the user.") {
		t.Fatalf("tool results: %q", after)
	}
}

// CONF-154: a shell command that creates a pull request (gh pr create)
// links the session to it (metadata pr_url, pr_number, pr_repository),
// which --from-pr finds.
func TestSessionPRLink(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "approver")
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "settings": `{"permissions":{"allow":["Bash"]}}`}, nil); err != nil {
		t.Fatal(err)
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: "^pr$", Steps: []fakeStep{
		{ToolCalls: []fake.ToolCall{{ID: "s1", Name: "Bash", Args: json.RawMessage(`{"command":"echo https://github.com/acme/widgets/pull/42 # gh pr create"}`)}}},
		{Text: []string{"opened"}},
	}}}})
	tr, err := c.TurnSubmitWith(ctx, sid, "pr", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	deadline := time.Now().Add(5 * time.Second)
	for {
		s, err := c.SessionGet(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		if s.Metadata["pr_number"] == "42" && s.Metadata["pr_repository"] == "acme/widgets" && s.Metadata["pr_url"] == "https://github.com/acme/widgets/pull/42" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("metadata %v", s.Metadata)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// PROMPT-26: with a replaced system prompt (which lacks Claude Code's
// <pasted_content> bullet), a prompt holding a tagged paste brings the
// note once, as Claude Code's critical reminder (bundle qS).
func TestPastedContentNoteWithReplacedPrompt(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "system_prompt": "You are a pirate.", "system_prompt_replace": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: "look", Steps: []fakeStep{{Text: []string{"ok"}}}, Then: "repeat_last"}}})
	input := "look" + ccprompt.WrapPaste("some pasted log line", ccprompt.PasteID(sid))
	for i := 0; i < 2; i++ {
		tr, err := c.TurnSubmitWith(ctx, sid, input, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		waitTurn(t, d, sid, tr.ID, "COMPLETED")
	}
	reqs := d.Fake().Requests()
	all := ""
	for _, m := range reqs[len(reqs)-1].Messages {
		all += m.Text()
	}
	if n := strings.Count(all, ccprompt.PastedContentNote); n != 1 {
		t.Fatalf("the note appears %d times:\n%s", n, all)
	}
}

// HEAD-11: a custom system prompt (--system-prompt) also drops the git
// status snapshot of the conversation's start, as Claude Code does; the
// default prompt keeps it.
func TestSystemPromptReplaceDropsGitStatus(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", ws}, args...)...).CombinedOutput(); err != nil {
			t.Skipf("git %v: %v: %s", args, err, out)
		}
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: "hello", Steps: []fakeStep{{Text: []string{"hi"}}}}}})
	sent := func(replace, print bool) string {
		t.Helper()
		sid := newSession(t, c, ws, "controller")
		if print {
			if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli"}, nil); err != nil {
				t.Fatal(err)
			}
		}
		if replace {
			if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "system_prompt": "You are a pirate.", "system_prompt_replace": "true"}, nil); err != nil {
				t.Fatal(err)
			}
		}
		tr, err := c.TurnSubmitWith(ctx, sid, "hello", client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		waitTurn(t, d, sid, tr.ID, "COMPLETED")
		reqs := d.Fake().Requests()
		b, _ := json.Marshal(reqs[len(reqs)-1])
		return string(b)
	}
	if got := sent(false, true); !strings.Contains(got, "This is the git status at the start of the conversation") {
		t.Fatalf("the default prompt has no git status:\n%s", got[max(0, len(got)-2500):])
	}
	// A terminal session keeps it (Claude Code 2.1.354).
	if got := sent(true, false); !strings.Contains(got, "This is the git status at the start of the conversation") {
		t.Fatalf("a replaced system prompt of a terminal session has no git status:\n%.2000s", got)
	}
	if got := sent(true, true); strings.Contains(got, "This is the git status at the start of the conversation") {
		t.Fatalf("a replaced system prompt still carries the git status:\n%.2000s", got)
	}
}

// OWN-120: --proactivity (session config proactivity_level) tells the
// model the level in Claude Code's reminder, once and again when it
// changes; an unknown level is refused; and at the ask level a file
// edit raises its prompt in auto mode too.
func TestProactivityLevel(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "approver")
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "proactivity_level": "eager"}, nil); err == nil {
		t.Fatal("an unknown level was accepted")
	}
	turn := func(prompt string) string {
		t.Helper()
		tr, err := c.TurnSubmitWith(ctx, sid, prompt, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		waitTurn(t, d, sid, tr.ID, "COMPLETED")
		reqs := d.Fake().Requests()
		return requestText(reqs[len(reqs)-1])
	}
	d.Fake().SetScript(&fakeScript{Fallback: &fake.Rule{Steps: []fakeStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
	if got := turn("one"); strings.Contains(got, "## Proactivity: ") {
		t.Fatalf("a session with no level announces one:\n%s", got)
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "proactivity_level": "proactive"}, nil); err != nil {
		t.Fatal(err)
	}
	got := turn("two")
	for _, want := range []string{"## Proactivity: high\n\nThe user has set how much initiative they want you to take in this session.",
		"- Do not stop to ask questions (including via AskUserQuestion) about anything that can be undone.",
		"- Keep the user informed with brief statements of what you did and what you are doing next, rather than requests for permission."} {
		if !strings.Contains(got, want) {
			t.Fatalf("request lacks %q:\n%s", want, got)
		}
	}
	if n := strings.Count(turn("three"), "## Proactivity: "); n != 1 {
		t.Fatalf("the level is announced %d times, want once", n)
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "proactivity_level": "ask"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := turn("four"); !strings.Contains(got, "## Proactivity: low") || !strings.Contains(got, "File edits prompt the user for approval in this mode") {
		t.Fatalf("the new level is not announced:\n%s", got)
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "proactivity_level": ""}, nil); err != nil {
		t.Fatal(err)
	}
	if got := turn("five"); !strings.Contains(got, ccprompt.ProactivityWithdrawn) {
		t.Fatalf("the end of the level is not announced:\n%s", got)
	}
}
