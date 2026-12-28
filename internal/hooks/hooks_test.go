package hooks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		matcher, subject string
		want             bool
	}{
		{"", "anything", true},
		{"*", "anything", true},
		{"Bash", "Bash", true},
		{"Bash", "execute_shell2", false},
		{"Write|Edit", "Edit", true},
		{"Write|Edit", "Read", false},
		// Claude Code 2.1.337 (g1n): anything but a name list is a
		// regular expression searched in the subject; no glob reading.
		{"mcp__*", "mcp__db__query", true},
		{"mcp__db__*", "mcp__web__get", false},
		{"mcp__.*__query", "mcp__db__query", true},
		{" write_* | git_* ", "git_commit", false},
		{"Write, Edit", "Edit", true},
		{"Write Edit", "Edit", false},
		{"general-*", "general-purpose", true},
		{"git_*_x", "git_commit_x", false},
		{"[", "[", false}, // an invalid expression matches nothing
		{"[", "x", false},
	}
	for _, c := range cases {
		if got := Match(c.matcher, c.subject); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.matcher, c.subject, got, c.want)
		}
	}
}

func TestParseHooksJSONBothShapes(t *testing.T) {
	doc := `{"permissions":{"ignored":true},"hooks":{
		"PreToolUse":[{"matcher":"Bash","command":"check.sh","timeout":5}],
		"PostToolUse":[{"matcher":"Write|Edit","hooks":[
			{"type":"command","command":"fmt.sh","timeout":"1500ms"},
			{"type":"command","command":"lint.sh"}]}],
		"Stop":[{"command":"notify.sh"}]}}`
	byEvent, warns, err := ParseHooksJSON([]byte(doc), "hooks")
	if err != nil || len(warns) != 0 {
		t.Fatal(err)
	}
	list := FromConfig(byEvent, "project", "/w/.sxh/settings.json")
	if len(list) != 4 {
		t.Fatalf("hooks = %+v", list)
	}
	if h := list[0]; h.Event != PreToolUse || h.Matcher != "Bash" || h.Timeout != 5*time.Second || h.Scope != "project" {
		t.Fatalf("flat hook = %+v", h)
	}
	if h := list[1]; h.Event != PostToolUse || h.Matcher != "Write|Edit" || h.Command != "fmt.sh" || h.Timeout != 1500*time.Millisecond {
		t.Fatalf("nested hook = %+v", h)
	}
	if got := Select(list, PostToolUse, "Edit"); len(got) != 2 {
		t.Fatalf("Select = %+v", got)
	}
	if got := Select(list, PostToolUse, "Read"); len(got) != 0 {
		t.Fatalf("Select = %+v", got)
	}

	// Claude Code 2.1.337 drops a bad entry with a warning and keeps the
	// rest of the file; unknown fields are stripped.
	for name, c := range map[string]struct {
		doc  string
		warn string
		kept int
	}{
		"unknown event": {`{"hooks":{"OnWhatever":[{"command":"x"}],"Stop":[{"command":"y"}]}}`, `Unknown hook event "OnWhatever" was ignored. Valid events: PreToolUse, PostToolUse,`, 1},
		"no command":    {`{"hooks":{"Stop":[{"matcher":"x"},{"command":"y"}]}}`, "Invalid command hook (command: Required); entry ignored.", 1},
		"no type":       {`{"hooks":{"Stop":[{"hooks":[{"command":"x"}]}]}}`, `Hook entry has no "type"; entry ignored. Valid types: command, prompt, agent, http, mcp_tool`, 0},
		"bad type":      {`{"hooks":{"Stop":[{"hooks":[{"type":"webhook","command":"x"}]}]}}`, `Unknown hook type "webhook"; entry ignored. Valid types:`, 0},
		"bad shell":     {`{"hooks":{"Stop":[{"command":"x","shell":"fish"}]}}`, "Invalid command hook (shell: Invalid enum value. Expected 'bash' | 'powershell', received 'fish'); entry ignored.", 0},
		"not a list":    {`{"hooks":{"Stop":{"command":"x"}}}`, `Hook event "Stop" must be an array of matchers; received an object. This entry was ignored.`, 0},
	} {
		got, warns, err := ParseHooksJSON([]byte(c.doc), "hooks")
		n := 0
		for _, l := range got {
			n += len(l)
		}
		if err != nil || n != c.kept || len(warns) != 1 || !strings.Contains(warns[0], c.warn) {
			t.Errorf("%s: kept %d, warnings %q, err %v", name, n, warns, err)
		}
	}
	// Fields of the other handler types and of command hooks load.
	all := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[
		{"type":"command","command":"x","async":true,"if":"Bash(git *)","once":true,"onFailure":"block","shell":"bash","future":1},
		{"type":"command","command":"/bin/echo","args":["a b"]},
		{"type":"http","url":"https://h.example/x","headers":{"A":"$T"},"allowedEnvVars":["T"]},
		{"type":"prompt","prompt":"ok? $ARGUMENTS","model":"m","continueOnBlock":true},
		{"type":"agent","prompt":"verify"},
		{"type":"mcp_tool","server":"s","tool":"t","input":{"p":"${tool_input.command}"}}]}]}}`
	byEvent, warns, err = ParseHooksJSON([]byte(all), "hooks")
	if err != nil || len(warns) != 0 {
		t.Fatalf("all types: %v %v", warns, err)
	}
	hl := FromConfig(byEvent, "user", "u")
	if len(hl) != 6 || !hl[0].Async || hl[0].If != "Bash(git *)" || !hl[0].Once || hl[0].OnFailure != "block" ||
		len(hl[1].Args) != 1 || hl[2].URL == "" || hl[2].Headers["A"] != "$T" || hl[3].Prompt == "" || !hl[3].ContinueOnBlock ||
		hl[4].TypeOf() != "agent" || hl[5].Server != "s" || string(hl[5].Input) == "" {
		t.Fatalf("all types = %+v", hl)
	}
	// A bad entry of a guard event is fatal: nothing of the file applies.
	if _, _, err := ParseHooksJSON([]byte(`{"hooks":{"PreToolUse":[{"hooks":[{"type":"command"}]}],"Stop":[{"command":"y"}]}}`), "hooks"); err == nil ||
		!strings.Contains(err.Error(), "Invalid command hook (command: Required); a PreToolUse/PermissionRequest hook that cannot be loaded") {
		t.Errorf("guard event: %v", err)
	}
	if _, _, err := ParseHooksJSON([]byte(`{`), "hooks"); err == nil {
		t.Error("not json: accepted")
	}
	if got, _, err := ParseHooksJSON([]byte(`{"other":1}`), "hooks"); err != nil || len(got) != 0 {
		t.Fatalf("no hooks key: %v %v", got, err)
	}
}

func TestLoadProjectSettings(t *testing.T) {
	ws := t.TempDir()
	if list, _, err := LoadProjectSettings(ws); err != nil || list != nil {
		t.Fatalf("missing file: %v %v", list, err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".sxh"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := ProjectSettingsPath(ws)
	if err := os.WriteFile(p, []byte(`{"hooks":{"SessionStart":[{"command":"echo hi"}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	list, _, err := LoadProjectSettings(ws)
	if err != nil || len(list) != 1 || list[0].Source != p || list[0].Scope != "project" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := os.WriteFile(p, []byte(`{"hooks":{"Nope":[],"Stop":[{"command":"y"}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if list, warns, err := LoadProjectSettings(ws); err != nil || len(list) != 1 || len(warns) != 1 {
		t.Fatalf("unknown event: %v %v %v", list, warns, err)
	}
	if err := os.WriteFile(p, []byte(`{"hooks":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadProjectSettings(ws); err == nil || !strings.Contains(err.Error(), p) {
		t.Fatalf("invalid file error = %v", err)
	}
}

func run(t *testing.T, h Hook, payload Payload) Outcome {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return (&Runner{}).Run(ctx, h, t.TempDir(), payload)
}

func TestRunExitCodes(t *testing.T) {
	ok := run(t, Hook{Event: PreToolUse, Command: "cat >/dev/null; exit 0"}, Payload{})
	if ok.ExitCode != 0 || ok.Blocked || ok.Message != "" {
		t.Fatalf("exit 0: %+v", ok)
	}
	blocked := run(t, Hook{Event: PreToolUse, Command: "echo 'rm is not allowed here' >&2; exit 2"}, Payload{})
	if blocked.ExitCode != 2 || !blocked.Blocked || blocked.Message != "rm is not allowed here" {
		t.Fatalf("exit 2: %+v", blocked)
	}
	failed := run(t, Hook{Event: PreToolUse, Command: "echo oops >&2; exit 7"}, Payload{})
	if failed.ExitCode != 7 || failed.Blocked || failed.Message != "oops" {
		t.Fatalf("exit 7 must not block: %+v", failed)
	}
	missing := run(t, Hook{Event: PreToolUse, Command: "/nonexistent/hook-binary"}, Payload{})
	if missing.Blocked || missing.ExitCode != 127 {
		t.Fatalf("missing command must not block: %+v", missing)
	}
}

func TestRunReceivesPayloadAndRunsInWorkspace(t *testing.T) {
	dir := t.TempDir()
	h := Hook{Event: PreToolUse, Command: `cat > payload.json; pwd > cwd.txt; echo "$SXH_PROJECT_DIR|$CLAUDE_PROJECT_DIR|$SXH_HOOK_EVENT" > env.txt`}
	p := Payload{SessionID: "s1", TurnID: "t1", ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"ls"}`), ToolUseID: "c1"}
	res := (&Runner{}).Dispatch(context.Background(), []Hook{h}, PreToolUse, "Bash", dir, p, nil)
	if len(res.Outcomes) != 1 || res.Outcomes[0].ExitCode != 0 || res.Blocked {
		t.Fatalf("result = %+v", res)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "payload.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("payload is not JSON: %s", raw)
	}
	if got["session_id"] != "s1" || got["hook_event_name"] != "PreToolUse" || got["tool_name"] != "Bash" ||
		got["cwd"] != dir || got["tool_input"].(map[string]any)["command"] != "ls" || got["tool_use_id"] != "c1" {
		t.Fatalf("payload = %s", raw)
	}
	if _, has := got["prompt"]; has {
		t.Fatalf("payload carries fields of other events: %s", raw)
	}
	cwd, _ := os.ReadFile(filepath.Join(dir, "cwd.txt"))
	real, _ := filepath.EvalSymlinks(dir)
	if got := strings.TrimSpace(string(cwd)); got != dir && got != real {
		t.Fatalf("hook ran in %q, want %q", got, dir)
	}
	env, _ := os.ReadFile(filepath.Join(dir, "env.txt"))
	if strings.TrimSpace(string(env)) != dir+"|"+dir+"|PreToolUse" {
		t.Fatalf("env = %q", env)
	}
}

func TestRunStdoutJSONDecisions(t *testing.T) {
	deny := run(t, Hook{Event: PreToolUse, Command: `echo '{"decision":"block","reason":"policy says no"}'`}, Payload{})
	if !deny.Blocked || deny.Message != "policy says no" || deny.Decision != "block" || deny.ExitCode != 0 {
		t.Fatalf("decision block: %+v", deny)
	}
	cc := run(t, Hook{Event: PreToolUse, Command: `echo '{"hookSpecificOutput":{"permissionDecision":"deny","permissionDecisionReason":"cc shape"}}'`}, Payload{})
	if !cc.Blocked || cc.Message != "cc shape" {
		t.Fatalf("permissionDecision deny: %+v", cc)
	}
	ctxOut := run(t, Hook{Event: PostToolUse, Command: `echo '{"additionalContext":"remember to run tests"}'`}, Payload{})
	if ctxOut.Blocked || ctxOut.AdditionalContext != "remember to run tests" {
		t.Fatalf("additionalContext: %+v", ctxOut)
	}
	allow := run(t, Hook{Event: PreToolUse, Command: `echo '{"decision":"approve"}'`}, Payload{})
	if allow.Blocked || allow.Decision != "allow" {
		t.Fatalf("approve: %+v", allow)
	}
	stop := run(t, Hook{Event: Stop, Command: `echo '{"continue":false,"stopReason":"halt"}'`}, Payload{})
	if !stop.Blocked || stop.Message != "halt" {
		t.Fatalf("continue=false: %+v", stop)
	}
	// Plain stdout is context only for prompt/session events.
	plain := run(t, Hook{Event: UserPromptSubmit, Command: `echo 'today is Tuesday'`}, Payload{})
	if plain.AdditionalContext != "today is Tuesday" {
		t.Fatalf("UserPromptSubmit stdout: %+v", plain)
	}
	if tool := run(t, Hook{Event: PreToolUse, Command: `echo 'just logging'`}, Payload{}); tool.AdditionalContext != "" {
		t.Fatalf("PreToolUse stdout became context: %+v", tool)
	}
}

func TestRunTimeoutKillsProcessTreeAndDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "survived")
	h := Hook{Event: PreToolUse, Timeout: 200 * time.Millisecond,
		Command: "(sleep 2; touch " + marker + ") & sleep 30"}
	start := time.Now()
	o := (&Runner{}).Run(context.Background(), h, dir, Payload{})
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("timeout not enforced: took %s", elapsed)
	}
	if !o.TimedOut || o.Blocked || o.ExitCode != -1 || !strings.Contains(o.Message, "timed out after 200ms") {
		t.Fatalf("outcome = %+v", o)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a child of the timed-out hook kept running")
	}
}

func TestRunHonoursContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	start := time.Now()
	o := (&Runner{}).Run(ctx, Hook{Event: Stop, Command: "sleep 30"}, t.TempDir(), Payload{})
	if time.Since(start) > 5*time.Second || o.TimedOut || o.Blocked || o.Message != "hook cancelled" {
		t.Fatalf("outcome = %+v after %s", o, time.Since(start))
	}
}

func TestDispatchRunsInParallelAndAggregates(t *testing.T) {
	dir := t.TempDir()
	list := []Hook{
		{Event: PreToolUse, Matcher: "Bash", Command: `sleep 1; echo '{"additionalContext":"ctx-1"}'`},
		{Event: PreToolUse, Matcher: "Read", Command: "touch wrong-matcher"},
		{Event: PostToolUse, Matcher: "*", Command: "touch wrong-event"},
		{Event: PreToolUse, Matcher: "*", Command: "sleep 1; echo denied >&2; exit 2"},
		{Event: PreToolUse, Matcher: "*", Command: "sleep 1; touch after-block"},
		// The same handler from another file runs once.
		{Event: PreToolUse, Matcher: "Bash", Command: "sleep 1; touch after-block", Scope: "project"},
		{Event: PreToolUse, Matcher: "*", Command: `echo '{"hookSpecificOutput":{"permissionDecision":"ask"}}'`},
	}
	var seen []string
	start := time.Now()
	res := (&Runner{}).Dispatch(context.Background(), list, PreToolUse, "Bash", dir, Payload{}, func(o Outcome) {
		seen = append(seen, o.Hook.Command)
	})
	if d := time.Since(start); d > 2500*time.Millisecond {
		t.Fatalf("hooks ran one after another: %s", d)
	}
	if !res.Blocked || res.Reason != "PreToolUse:Bash hook error: [sleep 1; echo denied >&2; exit 2]: denied" || res.Decision != "deny" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Outcomes) != 4 || len(seen) != 4 || len(res.Context) != 1 || res.Context[0] != "ctx-1" {
		t.Fatalf("outcomes = %+v seen = %v", res.Outcomes, seen)
	}
	if _, err := os.Stat(filepath.Join(dir, "after-block")); err != nil {
		t.Fatal("a hook after the blocking one did not run")
	}
	for _, f := range []string{"wrong-matcher", "wrong-event"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Fatalf("hook %s ran but must not", f)
		}
	}
}

func TestPreToolUseDecisionPrecedence(t *testing.T) {
	dec := func(d string) Hook {
		return Hook{Event: PreToolUse, Command: `echo '{"hookSpecificOutput":{"permissionDecision":"` + d + `","permissionDecisionReason":"` + d + `-why"}}'`}
	}
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{"allow", "ask"}, "ask"},
		{[]string{"allow", "defer", "ask"}, "defer"},
		{[]string{"defer", "deny", "allow"}, "deny"},
		{[]string{"allow"}, "allow"},
	} {
		var list []Hook
		for _, d := range c.in {
			list = append(list, dec(d))
		}
		res := (&Runner{}).Dispatch(context.Background(), list, PreToolUse, "Bash", t.TempDir(), Payload{}, nil)
		if res.Decision != c.want || res.DecisionReason != c.want+"-why" {
			t.Errorf("%v: decision %q (%q)", c.in, res.Decision, res.DecisionReason)
		}
	}
}

// OWN-122: a PreToolUse hook's continue: false does not refuse the call
// (Claude Code 2.1.358 runs it and ends the turn after it; live, parity
// run oddhooks/pre-continue-false); other events keep the block.
func TestPreToolUseContinueFalseDoesNotBlock(t *testing.T) {
	pre := run(t, Hook{Event: PreToolUse, Command: `echo '{"continue":false,"stopReason":"halt here"}'`}, Payload{ToolName: "Bash"})
	if !pre.Stopped || pre.StopReason != "halt here" || pre.Blocked {
		t.Fatalf("PreToolUse: %+v", pre)
	}
	ups := run(t, Hook{Event: UserPromptSubmit, Command: `echo '{"continue":false,"stopReason":"halt"}'`}, Payload{})
	if !ups.Stopped || !ups.Blocked {
		t.Fatalf("UserPromptSubmit: %+v", ups)
	}
}
