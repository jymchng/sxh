package plugineval

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestLoadCase(t *testing.T) {
	dir := t.TempDir()
	c := filepath.Join(dir, "first-case")
	write(t, filepath.Join(c, "prompt.md"), "---\nmax_turns: 4\nallowed_tools: [Read, Skill]\ntags: [smoke]\nenv:\n  EVAL_X: \"1\"\n---\n\nWrite me a commit message.\n")
	write(t, filepath.Join(c, "graders", "criteria.md"), "---\ntype: llm\nweight: 2\n---\nThe message is in the imperative mood.\n")
	write(t, filepath.Join(c, "graders", "skill-fired.md"), "---\ntype: tool_used\ntool: Skill\ninput_match: '\"skill\"\\s*:\\s*\"(?:[\\w-]+:)?commit\"'\n---\n")
	cs, err := LoadCase(c)
	if err != nil {
		t.Fatal(err)
	}
	if cs.Name != "first-case" || cs.Prompt != "Write me a commit message." || cs.MaxTurns != 4 || cs.Runs != 3 || cs.TimeoutSeconds != 300 ||
		len(cs.Graders) != 2 || cs.Graders[0].Weight != 2 || cs.Graders[0].Criteria != "The message is in the imperative mood." || cs.Env["EVAL_X"] != "1" {
		t.Fatalf("case = %+v", cs)
	}
	// Errors.
	bad := filepath.Join(dir, "bad")
	write(t, filepath.Join(bad, "prompt.md"), "---\nmax_turn: 4\n---\nHi\n")
	if _, err := LoadCase(bad); err == nil || !strings.Contains(err.Error(), `unknown key "max_turn"`) {
		t.Fatalf("err = %v", err)
	}
	nog := filepath.Join(dir, "nog")
	write(t, filepath.Join(nog, "prompt.md"), "Hi\n")
	if _, err := LoadCase(nog); err == nil || !strings.Contains(err.Error(), `invalid case.yaml: "graders"`) {
		t.Fatalf("err = %v", err)
	}
	env := filepath.Join(dir, "env")
	write(t, filepath.Join(env, "prompt.md"), "---\nenv:\n  HOME: x\n---\nHi\n")
	write(t, filepath.Join(env, "graders", "g.md"), "---\ntype: regex\n---\nhi\n")
	if _, err := LoadCase(env); err == nil || !strings.Contains(err.Error(), "EVAL_") {
		t.Fatalf("err = %v", err)
	}
	// case.yaml alone.
	y := filepath.Join(dir, "yaml-case")
	write(t, filepath.Join(y, "case.yaml"), "schema_version: \"1.1\"\nname: changelog-from-diff\ntags: [smoke]\ncontext:\n  add_dirs: [resources]\nexecution:\n  prompt: Summarise the diff.\n  max_turns: 3\ngraders:\n  - type: regex\n    pattern: '(?:added|fixed)'\n    flags: i\n")
	ys, err := LoadCase(y)
	if err != nil || ys.Name != "changelog-from-diff" || ys.MaxTurns != 3 || ys.AddDirs[0] != "resources" || ys.Graders[0].Pattern != "(?:added|fixed)" {
		t.Fatalf("yaml case = %+v, %v", ys, err)
	}
	cases, badCases, err := Discover(dir)
	if err != nil || len(cases) != 2 || len(badCases) != 3 {
		t.Fatalf("discover = %d %v %v", len(cases), badCases, err)
	}
	if _, err := EvalDir("/p", "../x", nil); err == nil {
		t.Fatal("eval dir outside the plugin accepted")
	}
	if d, _ := EvalDir("/p", "", []string{"quality/evals"}); d != "/p/quality/evals" {
		t.Fatal(d)
	}
}

func TestGraders(t *testing.T) {
	ws := t.TempDir()
	write(t, filepath.Join(ws, "out.txt"), "done")
	tr := ParseTrace([]byte(`{"type":"system","subtype":"init"}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"a.go"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"package a"}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"kit:commit"}},{"type":"text","text":"Rename getUser to fetchUser"}]}}
{"type":"result","subtype":"success","result":"Rename getUser to fetchUser","total_cost_usd":0.25,"num_turns":2}
`))
	if len(tr.Calls) != 2 || tr.LastMessage != "Rename getUser to fetchUser" || tr.CostUSD != 0.25 || !strings.Contains(tr.Text, "tool_result package a") {
		t.Fatalf("trace = %+v", tr)
	}
	v := runView{trace: tr, workspace: ws, created: []string{"out.txt"}}
	one, zero := 1, 0
	yes := true
	cases := []struct {
		g    Grader
		pass bool
	}{
		{Grader{Type: GradeRegex, Pattern: "^rename", Flags: "i"}, true},
		{Grader{Type: GradeRegex, Pattern: "rename"}, false},
		{Grader{Type: GradeRegex, Pattern: "User", Match: "count:2"}, true},
		{Grader{Type: GradeRegex, Pattern: "delete", Match: "not_contains"}, true},
		{Grader{Type: GradeRegex, Pattern: "tool_use Skill", Target: "trace"}, true},
		{Grader{Type: GradeRegex, Pattern: "done", Target: map[string]any{"source": "file", "path": "out.txt"}}, true},
		{Grader{Type: GradeRegex, Pattern: "out.txt", Target: "files"}, true},
		{Grader{Type: GradeToolUsed, Tool: "Skill", InputMatch: `"skill"\s*:\s*"(?:[\w-]+:)?commit"`}, true},
		{Grader{Type: GradeToolUsed, Tool: "Bash", Min: &zero, Max: &zero}, true},
		{Grader{Type: GradeToolUsed, Tool: "Read", Max: &one}, true},
		{Grader{Type: GradeToolOrder, Before: "Read", After: map[string]any{"tool": "Skill"}}, true},
		{Grader{Type: GradeToolOrder, Before: "Skill", After: "Read"}, false},
		{Grader{Type: GradeFileExists, Path: "out.txt"}, true},
		{Grader{Type: GradeFileExists, Path: "*.txt", Exists: &yes}, true},
		{Grader{Type: GradeFileExists, Path: "nope.txt"}, false},
	}
	for i, c := range cases {
		if got, reason, _ := grade(context.Background(), c.g, v, nil); got != c.pass {
			t.Errorf("case %d (%s): passed %v (%s)", i, c.g.Type, got, reason)
		}
	}
	votes := []string{"FAIL\nno", "PASS\nyes", "PASS - ok"}
	n := 0
	judge := func(ctx context.Context, prompt string) (string, float64, error) {
		n++
		if !strings.Contains(prompt, "imperative") || !strings.Contains(prompt, "Rename getUser") {
			t.Errorf("judge prompt = %s", prompt)
		}
		return votes[n-1], 0.01, nil
	}
	ok, reason, cost := grade(context.Background(), Grader{Type: GradeLLM, Criteria: "imperative mood"}, v, judge)
	if !ok || n != 3 || cost < 0.029 || !strings.HasPrefix(reason, "2 of 3 votes PASS") {
		t.Fatalf("llm = %v %q %v (%d votes)", ok, reason, cost, n)
	}
	if !excluded(Grader{Type: GradeToolUsed, Tool: "Skill"}) || excluded(Grader{Type: GradeToolUsed, Tool: "Skill", Arm: "both"}) || !excluded(Grader{Type: GradeRegex, Target: "mock_calls"}) {
		t.Fatal("excluded")
	}
}

// fakeSxh is a stand-in for sxh's print mode: with --plugin-dir it calls
// the plugin's skill and writes a file; without, it only answers. The
// judge (--output-format json) votes PASS when the output names the
// skill.
const fakeSxh = `#!/bin/sh
prompt=$(cat)
plugin=""
json=""
while [ $# -gt 0 ]; do
  case "$1" in
    --plugin-dir) plugin="$2"; shift ;;
    --output-format) [ "$2" = json ] && json=1; shift ;;
  esac
  shift
done
if [ -n "$json" ]; then
  case "$prompt" in
    *"I used the skill"*) printf '%s\n' '{"type":"result","result":"PASS\nit did","total_cost_usd":0.001}' ;;
    *) printf '%s\n' '{"type":"result","result":"FAIL\nit did not","total_cost_usd":0.001}' ;;
  esac
  exit 0
fi
echo '{"type":"system","subtype":"init"}'
if [ -n "$plugin" ]; then
  echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"kit:hello"}}]}}'
  echo hello > made.txt
  echo '{"type":"result","subtype":"success","result":"I used the skill. EVAL='"$EVAL_X"'","total_cost_usd":0.01,"num_turns":2}'
else
  echo '{"type":"result","subtype":"success","result":"I answered alone","total_cost_usd":0.01,"num_turns":1}'
fi
`

func pluginFixture(t *testing.T) Plugin {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"kit","version":"1.0.0","mcpServers":{"tracker":{"command":"tracker-server"},"other":{"command":"other-server"}}}`)
	write(t, filepath.Join(dir, "skills", "hello", "SKILL.md"), "---\ndescription: hi\n---\nHi\n")
	c := filepath.Join(dir, "evals", "greets")
	write(t, filepath.Join(c, "prompt.md"), "---\nruns: 2\nenv:\n  EVAL_X: \"7\"\n---\nSay hello.\n")
	write(t, filepath.Join(c, "graders", "file.md"), "---\ntype: file_exists\npath: made.txt\n---\n")
	write(t, filepath.Join(c, "graders", "judge.md"), "---\ntype: llm\n---\nThe agent used the skill.\n")
	write(t, filepath.Join(c, "graders", "skill.md"), "---\ntype: tool_used\ntool: Skill\n---\n")
	write(t, filepath.Join(dir, "evals", "mocks", "tracker", "create_issue.md"), "---\nexpect:\n  title: string\n---\nCreated issue #4821: {{input.title}}\n")
	return Plugin{Name: "kit", Dir: dir, EvalDir: filepath.Join(dir, "evals")}
}

func TestRunTwoArms(t *testing.T) {
	p := pluginFixture(t)
	exe := filepath.Join(t.TempDir(), "sxh")
	write(t, exe, fakeSxh)
	cases, bad, err := Discover(p.EvalDir)
	if err != nil || len(bad) != 0 || len(cases) != 1 {
		t.Fatalf("discover: %v %v", bad, err)
	}
	results := t.TempDir()
	res := Run(context.Background(), p, cases, Options{Exe: exe, Threshold: 1, Concurrency: 2, ResultsDir: results})
	c := res.Cases[0]
	if len(c.Arms.With) != 2 || len(c.Arms.Without) != 2 {
		t.Fatalf("arms = %+v", c.Arms)
	}
	w := c.Arms.With[0]
	if w.Error != "" || w.Score != 1 || strings.Join(w.FilesCreated, ",") != "made.txt" {
		t.Fatalf("with run = %+v", w)
	}
	if !strings.Contains(strings.Join(w.Notes, ";"), "mocked: tracker") || !strings.Contains(strings.Join(w.Notes, ";"), "not started (no mock; --allow-real-servers starts it): other") {
		t.Fatalf("notes = %v", w.Notes)
	}
	// The Skill grader is left out of a two-arm score; the without arm
	// fails the file and judge graders.
	wo := c.Arms.Without[0]
	if wo.Score != 0 || c.Aggregates.Score != 1 || *c.Aggregates.ScoreWithout != 0 || *c.Aggregates.Delta != 1 || !c.Aggregates.Passed {
		t.Fatalf("aggregates = %+v without %+v", c.Aggregates, wo)
	}
	for _, v := range wo.Graders {
		if v.Type == GradeToolUsed && v.Scored {
			t.Fatal("Skill grader scored in a two-arm run")
		}
	}
	if res.Aggregates.CasesPassed != 1 || *res.Aggregates.MeanDelta != 1 || res.Partial {
		t.Fatalf("result = %+v", res.Aggregates)
	}
	// The env reaches the run.
	b, _ := os.ReadFile(w.Trace)
	if !strings.Contains(string(b), "EVAL=7") {
		t.Fatalf("trace = %s", b)
	}
	var sb strings.Builder
	WriteTable(&sb, res)
	out := sb.String()
	if !strings.HasPrefix(out, "CASE   WITH  W/OUT Δ      RUNS COST    NOTES\ngreets 1.00  0.00  +1.00  4    $0.") || !strings.Contains(out, "1 case(s) · mean Δ +1.00 · ") {
		t.Fatalf("table:\n%s", out)
	}
	report, err := WriteFiles(res, results, "")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	jb, _ := os.ReadFile(filepath.Join(results, "aggregate-result.json"))
	if err := json.Unmarshal(jb, &doc); err != nil || doc["schemaVersion"].(float64) != 1 || doc["partial"] != false {
		t.Fatalf("aggregate = %s", jb)
	}
	if hb, _ := os.ReadFile(report); !strings.Contains(string(hb), "greets") {
		t.Fatal("report has no case")
	}

	// A cost ceiling stops the runs that are not started yet.
	res = Run(context.Background(), p, cases, Options{Exe: exe, Threshold: 1, Ablation: AblationNone, MaxCostUSD: 0.005, ResultsDir: t.TempDir()})
	if !res.Partial || res.PartialReason != PartialCost || !res.Cases[0].Arms.With[1].NotStarted {
		t.Fatalf("partial = %+v", res)
	}
}

func TestMockServer(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "create_issue.md"), "---\nexpect:\n  title: string\n  priority: [low, medium, high]\n---\nCreated issue #4821: {{input.title}} {{file:fixtures/x.txt}}\n")
	write(t, filepath.Join(dir, "fail.md"), "---\nerror: true\n---\nboom\n")
	write(t, filepath.Join(dir, "fixtures", "x.txt"), "FIX")
	log := filepath.Join(t.TempDir(), "calls.jsonl")
	cfg := MockConfig{Server: "tracker", Dirs: []string{dir}, FixtureRoots: []string{dir}, Log: log}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() { _ = ServeMock(context.Background(), cfg, inR, outW); outW.Close() }()
	rd := bufio.NewReader(outR)
	call := func(req string) map[string]any {
		t.Helper()
		if _, err := io.WriteString(inW, req+"\n"); err != nil {
			t.Fatal(err)
		}
		line, err := rd.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal([]byte(line), &m)
		return m
	}
	if r := call(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`); r["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("init = %v", r)
	}
	tools := call(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["name"] != "create_issue" {
		t.Fatalf("tools = %v", tools)
	}
	text := func(r map[string]any) (string, bool) {
		res := r["result"].(map[string]any)
		return res["content"].([]any)[0].(map[string]any)["text"].(string), res["isError"].(bool)
	}
	got, isErr := text(call(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_issue","arguments":{"title":"Bug","priority":"high"}}}`))
	if got != "Created issue #4821: Bug FIX" || isErr {
		t.Fatalf("call = %q %v", got, isErr)
	}
	got, isErr = text(call(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"create_issue","arguments":{"title":"Bug","priority":"urgent"}}}`))
	if !isErr || !strings.Contains(got, "input guard") {
		t.Fatalf("guard = %q", got)
	}
	if _, isErr = text(call(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"fail","arguments":{}}}`)); !isErr {
		t.Fatal("error mock is not an error")
	}
	inW.Close()
	b, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], `"abort":true`) {
		t.Fatalf("log = %s", b)
	}
}
