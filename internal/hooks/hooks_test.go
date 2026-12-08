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
	byEvent, err := ParseHooksJSON([]byte(doc), "hooks")
	if err != nil {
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

	for name, bad := range map[string]string{
		"unknown event": `{"hooks":{"OnWhatever":[{"command":"x"}]}}`,
		"no command":    `{"hooks":{"Stop":[{"matcher":"x"}]}}`,
		"bad type":      `{"hooks":{"Stop":[{"type":"http","command":"x"}]}}`,
		"unknown field": `{"hooks":{"Stop":[{"command":"x","async":true}]}}`,
		"huge timeout":  `{"hooks":{"Stop":[{"command":"x","timeout":99999}]}}`,
		"not json":      `{`,
	} {
		if _, err := ParseHooksJSON([]byte(bad), "hooks"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got, err := ParseHooksJSON([]byte(`{"other":1}`), "hooks"); err != nil || len(got) != 0 {
		t.Fatalf("no hooks key: %v %v", got, err)
	}
}

func TestLoadProjectSettings(t *testing.T) {
	ws := t.TempDir()
	if list, err := LoadProjectSettings(ws); err != nil || list != nil {
		t.Fatalf("missing file: %v %v", list, err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".sxh"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := ProjectSettingsPath(ws)
	if err := os.WriteFile(p, []byte(`{"hooks":{"SessionStart":[{"command":"echo hi"}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := LoadProjectSettings(ws)
	if err != nil || len(list) != 1 || list[0].Source != p || list[0].Scope != "project" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := os.WriteFile(p, []byte(`{"hooks":{"Nope":[]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProjectSettings(ws); err == nil || !strings.Contains(err.Error(), p) {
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
	if allow.Blocked || allow.Decision != "approve" {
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

func TestDispatchStopsAtFirstBlockAndCollectsContext(t *testing.T) {
	dir := t.TempDir()
	list := []Hook{
		{Event: PreToolUse, Matcher: "Bash", Command: `echo '{"additionalContext":"ctx-1"}'`},
		{Event: PreToolUse, Matcher: "Read", Command: "touch wrong-matcher"},
		{Event: PostToolUse, Matcher: "*", Command: "touch wrong-event"},
		{Event: PreToolUse, Matcher: "*", Command: "echo denied >&2; exit 2"},
		{Event: PreToolUse, Matcher: "*", Command: "touch after-block"},
	}
	var seen []string
	res := (&Runner{}).Dispatch(context.Background(), list, PreToolUse, "Bash", dir, Payload{}, func(o Outcome) {
		seen = append(seen, o.Hook.Command)
	})
	if !res.Blocked || res.Reason != "PreToolUse:Bash hook error: ["+res.Outcomes[len(res.Outcomes)-1].Hook.Command+"]: denied" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Outcomes) != 2 || len(seen) != 2 || len(res.Context) != 1 || res.Context[0] != "ctx-1" {
		t.Fatalf("outcomes = %+v seen = %v", res.Outcomes, seen)
	}
	for _, f := range []string{"wrong-matcher", "wrong-event", "after-block"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Fatalf("hook %s ran but must not", f)
		}
	}
}
