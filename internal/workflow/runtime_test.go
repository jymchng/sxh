package workflow

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSpawner answers agents from a function of the request.
type fakeSpawner struct {
	mu    sync.Mutex
	calls []AgentRequest
	fn    func(AgentRequest) AgentOutcome
}

func (f *fakeSpawner) RunAgent(_ context.Context, req AgentRequest, ev AgentEvents) AgentOutcome {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	n := len(f.calls)
	f.mu.Unlock()
	id := fmt.Sprintf("a%016x", n)
	ev.Started(id, "")
	ev.Progress(100, 1, "Bash", "ls")
	out := AgentOutcome{Text: "ok:" + req.Prompt}
	if f.fn != nil {
		out = f.fn(req)
	}
	out.AgentID = id
	return out
}

func (f *fakeSpawner) prompts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		out = append(out, c.Prompt)
	}
	return out
}

func runScript(t *testing.T, script string, sp Spawner, opts Options) Result {
	t.Helper()
	_, body, err := ParseMeta(script, true)
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	opts.Spawner = sp
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return Run(ctx, body, opts)
}

const head = "export const meta = { name: 't', description: 'd' }\n"

func TestRunAgentText(t *testing.T) {
	sp := &fakeSpawner{}
	var rows []Progress
	res := runScript(t, head+"const r = await agent('hello', {label: 'L'}); return {r, args}", sp,
		Options{Args: json.RawMessage(`{"x":1}`), OnProgress: func(p Progress) { rows = append(rows, p) }})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if string(res.Value) != `{"r":"ok:hello","args":{"x":1}}` {
		t.Fatalf("value %s", res.Value)
	}
	if res.AgentCount != 1 {
		t.Fatalf("count %d", res.AgentCount)
	}
	states := []string{}
	for _, p := range rows {
		if p.Type == "workflow_agent" {
			states = append(states, p.State)
			if p.Label != "L" {
				t.Fatalf("label %q", p.Label)
			}
		}
	}
	if strings.Join(states, ",") != "start,start,start,progress,done" {
		t.Fatalf("states %v", states)
	}
}

func TestParallelAndFailures(t *testing.T) {
	sp := &fakeSpawner{}
	res := runScript(t, head+`
const r = await parallel([() => agent('a'), () => { throw new Error('boom') }, () => agent('b')])
return r`, sp, Options{})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if string(res.Value) != `["ok:a",null,"ok:b"]` {
		t.Fatalf("value %s", res.Value)
	}
	if len(res.Failures) != 1 || res.Failures[0] != "parallel[1] failed: boom" {
		t.Fatalf("failures %v", res.Failures)
	}
	if len(res.Logs) != 1 || res.Logs[0] != "parallel[1] failed: boom" {
		t.Fatalf("logs %v", res.Logs)
	}
	res = runScript(t, head+`return await parallel([agent('x')])`, sp, Options{})
	if !strings.Contains(res.Error, "parallel() expects an array of functions, not promises. Wrap each call: () => agent(...)") {
		t.Fatalf("error %q", res.Error)
	}
}

func TestPipeline(t *testing.T) {
	sp := &fakeSpawner{}
	res := runScript(t, head+`
return await pipeline([1, 2, 3],
  (x) => x === 2 ? null : agent('item ' + x),
  (prev, item, i) => prev + '|' + item + '|' + i)`, sp, Options{})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if string(res.Value) != `["ok:item 1|1|0",null,"ok:item 3|3|2"]` {
		t.Fatalf("value %s", res.Value)
	}
	res = runScript(t, head+`return await pipeline([1], 3)`, sp, Options{})
	if !strings.Contains(res.Error, "pipeline() stages must be functions") {
		t.Fatalf("error %q", res.Error)
	}
}

func TestSchema(t *testing.T) {
	sp := &fakeSpawner{fn: func(r AgentRequest) AgentOutcome {
		if strings.Contains(r.Prompt, "miss") {
			return AgentOutcome{Text: "no tool"}
		}
		if string(r.Schema) != `{"type":"object","properties":{"n":{"type":"number"}}}` {
			return AgentOutcome{Err: errors.New("schema " + string(r.Schema))}
		}
		return AgentOutcome{Structured: json.RawMessage(`{"n":3}`)}
	}}
	s := `const schema = {type: 'object', properties: {n: {type: 'number'}}}
`
	res := runScript(t, head+s+`const r = await agent('count', {schema}); return r.n + 1`, sp, Options{})
	if res.Error != "" || string(res.Value) != "4" {
		t.Fatalf("res %+v", res)
	}
	res = runScript(t, head+s+`return await agent('miss', {schema})`, sp, Options{})
	if !strings.Contains(res.Error, "agent({schema}): subagent completed without calling StructuredOutput (after in-conversation nudge)") {
		t.Fatalf("error %q", res.Error)
	}
}

func TestNullResults(t *testing.T) {
	sp := &fakeSpawner{fn: func(r AgentRequest) AgentOutcome {
		if r.Prompt == "skip" {
			return AgentOutcome{Skipped: true}
		}
		return AgentOutcome{APIError: "overloaded"}
	}}
	res := runScript(t, head+`return [await agent('skip'), await agent('api', {label: 'X'})]`, sp, Options{})
	if string(res.Value) != "[null,null]" || len(res.Failures) != 1 || res.Failures[0] != "[X] failed: overloaded" {
		t.Fatalf("res %+v", res)
	}
}

func TestDeterminismShims(t *testing.T) {
	sp := &fakeSpawner{}
	for src, want := range map[string]string{
		"return Date.now()":            "Error: Date.now() / new Date() are unavailable in workflow scripts (breaks resume). Stamp results after the workflow returns, or pass timestamps via args.",
		"return new Date()":            "Error: Date.now() / new Date() are unavailable",
		"return Math.random()":         "Error: Math.random() is unavailable in workflow scripts (breaks resume). For N independent samples, include the index in the agent label or prompt.",
		"return new Date(0).getTime()": "",
	} {
		res := runScript(t, head+src, sp, Options{})
		if want == "" {
			if res.Error != "" || string(res.Value) != "0" {
				t.Fatalf("%s: %+v", src, res)
			}
			continue
		}
		if !strings.HasPrefix(res.Error, want) {
			t.Fatalf("%s: %q", src, res.Error)
		}
	}
	if !UsesNondeterminism(head+"const x = Date.now()") || !UsesNondeterminism(head+"new Date()") ||
		!UsesNondeterminism(head+"Math.random()") || UsesNondeterminism(head+"new Date(1)") {
		t.Fatal("UsesNondeterminism")
	}
}

func TestSyncTimeout(t *testing.T) {
	res := runScript(t, head+"while (true) {}", &fakeSpawner{}, Options{SyncTimeout: 200 * time.Millisecond})
	if res.Error != "Error: Script execution timed out after 200ms" {
		t.Fatalf("error %q", res.Error)
	}
}

// A script that returned to the host once and then keeps queueing
// promise jobs (Claude Code 2.1.358, live: `while(true){ await null }`).
func TestTimeoutWithoutYielding(t *testing.T) {
	res := runScript(t, head+"while (true) { await null }", &fakeSpawner{}, Options{SyncTimeout: 200 * time.Millisecond})
	if want := "Error: Script execution timed out after 200ms without yielding\n    at value (evalmachine.<anonymous>:11:30)\n    at <anonymous> (evalmachine.<anonymous>:1:42)"; res.Error != want {
		t.Fatalf("error %q", res.Error)
	}
}

// Stack lines as Claude Code 2.1.358 writes them (live,
// tests/parity/told/auto-workflow-runs).
func TestErrorStackAsClaudeCode(t *testing.T) {
	res := runScript(t, head+"throw new Error('zwr boom')\n", &fakeSpawner{}, Options{})
	if want := "Error: zwr boom\n    at <anonymous> (workflow.js:2:7)\n    at workflow.js:4:1271\n    at runInContext (native)"; res.Error != want {
		t.Fatalf("thrown in the script:\n%q\nwant\n%q", res.Error, want)
	}
	res = runScript(t, head+"function f() { throw new TypeError('inner') }\nf()\n", &fakeSpawner{}, Options{})
	if !strings.HasPrefix(res.Error, "TypeError: inner\n    at f (workflow.js:2:") || !strings.HasSuffix(res.Error, "\n    at runInContext (native)") || strings.Contains(res.Error, "\tat ") {
		t.Fatalf("thrown in a function: %q", res.Error)
	}
	// The harness's own errors carry no stack.
	res = runScript(t, head+"return await parallel('nope')\n", &fakeSpawner{}, Options{})
	if res.Error != "TypeError: parallel() expects an array of functions" {
		t.Fatalf("raised by the harness: %q", res.Error)
	}
}

func TestPhasesAndLogs(t *testing.T) {
	var rows []Progress
	res := runScript(t, head+`phase('B'); log('hi'); console.warn('w', {a:1}); await agent('p'); return 1`, &fakeSpawner{},
		Options{SeedPhases: []string{"A", "B"}, OnProgress: func(p Progress) { rows = append(rows, p) }})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	var got []string
	for _, p := range rows {
		switch p.Type {
		case "workflow_phase":
			got = append(got, fmt.Sprintf("phase %d %s", p.Index, p.Title))
		case "workflow_log":
			got = append(got, "log "+p.Message)
		case "workflow_agent":
			if p.State == "done" {
				got = append(got, fmt.Sprintf("agent phase %d %s label %s", p.PhaseIndex, p.PhaseTitle, p.Label))
			}
		}
	}
	want := `phase 1 A|phase 2 B|log hi|log [warn] w {"a":1}|agent phase 2 B label p`
	if strings.Join(got, "|") != want {
		t.Fatalf("got %s", strings.Join(got, "|"))
	}
}

// TestCacheKeysMatchClaudeCode checks the journal keys against a run of
// Claude Code 2.1.337 (testdata: the live capture of a two-agent
// parallel workflow with a schema).
func TestCacheKeysMatchClaudeCode(t *testing.T) {
	script, err := os.ReadFile("testdata/count-readme-lines.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sp := &fakeSpawner{fn: func(AgentRequest) AgentOutcome { return AgentOutcome{Structured: json.RawMessage(`{"lines":1}`)} }}
	res := runScript(t, string(script), sp, Options{Journal: NewJournal(dir), Concurrency: 1})
	if res.Error != "" || string(res.Value) != `{"sum":2}` {
		t.Fatalf("res %+v", res)
	}
	want := map[string]string{}
	f, _ := os.Open("testdata/count-readme-lines.journal.jsonl")
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e JournalEntry
		_ = json.Unmarshal(sc.Bytes(), &e)
		if e.Type == "started" {
			want[e.Label] = e.Key
		}
	}
	got := map[string]string{}
	b, _ := os.ReadFile(filepath.Join(dir, JournalFile))
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e JournalEntry
		_ = json.Unmarshal([]byte(line), &e)
		if e.Type == "started" {
			got[e.Label] = e.Key
		}
	}
	if len(want) != 2 || got["Count README A"] != want["Count README A"] || got["Count README B"] != want["Count README B"] {
		t.Fatalf("keys\n got %v\nwant %v", got, want)
	}
}

func TestResume(t *testing.T) {
	dir := t.TempDir()
	sp := &fakeSpawner{}
	script := head + `const a = await agent('one'); const [b, c] = await parallel([() => agent('two'), () => agent('three')]); return [a, b, c, await agent('four')]`
	res := runScript(t, script, sp, Options{Journal: NewJournal(dir)})
	if res.Error != "" || len(sp.prompts()) != 4 {
		t.Fatalf("first run %+v %v", res, sp.prompts())
	}
	// Same script: everything from cache.
	sp2 := &fakeSpawner{}
	res = runScript(t, script, sp2, Options{Journal: NewJournal(dir)})
	if res.Error != "" || len(sp2.prompts()) != 0 || string(res.Value) != `["ok:one","ok:two","ok:three","ok:four"]` {
		t.Fatalf("resume %+v %v", res, sp2.prompts())
	}
	if res.JournalReplay != "Resume: 4 of the journal's 4 saved results served from cache." {
		t.Fatalf("replay %q", res.JournalReplay)
	}
	// Edit the third call: the first two come from cache, the rest run.
	sp3 := &fakeSpawner{}
	edited := strings.Replace(script, "'three'", "'THREE'", 1)
	var logs []string
	res = runScript(t, edited, sp3, Options{Journal: NewJournal(dir), OnProgress: func(p Progress) {
		if p.Type == "workflow_log" {
			logs = append(logs, p.Message)
		}
	}})
	if res.Error != "" || strings.Join(sp3.prompts(), ",") != "THREE,four" {
		t.Fatalf("edited %+v %v", res, sp3.prompts())
	}
	wantLog := "Resume: 2 of the journal's 4 saved results served from cache. Call 3 and every call after it run fresh, not from cache: it has no saved result"
	if len(logs) == 0 || !strings.HasPrefix(logs[0], wantLog) {
		t.Fatalf("logs %v", logs)
	}
}

func TestResumeAfterFailure(t *testing.T) {
	dir := t.TempDir()
	fail := true
	sp := &fakeSpawner{fn: func(r AgentRequest) AgentOutcome {
		if r.Prompt == "two" && fail {
			return AgentOutcome{Err: errors.New("broke")}
		}
		return AgentOutcome{Text: "ok:" + r.Prompt}
	}}
	script := head + `return [await agent('one'), await agent('two'), await agent('three')]`
	res := runScript(t, script, sp, Options{Journal: NewJournal(dir)})
	if !strings.HasPrefix(res.Error, "Error: broke") {
		t.Fatalf("first %+v", res)
	}
	fail = false
	sp.calls = nil
	res = runScript(t, script, sp, Options{Journal: NewJournal(dir)})
	if res.Error != "" || strings.Join(sp.prompts(), ",") != "two,three" {
		t.Fatalf("resume %+v %v", res, sp.prompts())
	}
	if !strings.Contains(res.JournalReplay, "Call 2 and every call after it run fresh, not from cache: it left no saved result in the earlier run") {
		t.Fatalf("replay %q", res.JournalReplay)
	}
}

func TestChildWorkflow(t *testing.T) {
	sp := &fakeSpawner{}
	resolve := func(_ context.Context, name, path string) (Child, error) {
		if name != "inner" {
			return Child{}, fmt.Errorf("workflow('%s'): no workflow with that name. Available: inner", name)
		}
		_, body, err := ParseMeta("export const meta = {name: 'inner', description: 'i'}\nlog('in'); return (await agent('c')) + ':' + args", true)
		return Child{Name: "inner", Script: body}, err
	}
	var rows []Progress
	res := runScript(t, head+`return await workflow('inner', 7)`, sp, Options{Resolve: resolve, OnProgress: func(p Progress) { rows = append(rows, p) }})
	if res.Error != "" || string(res.Value) != `"ok:c:7"` {
		t.Fatalf("res %+v", res)
	}
	var logs []string
	phase := ""
	for _, p := range rows {
		if p.Type == "workflow_log" {
			logs = append(logs, p.Message)
		}
		if p.Type == "workflow_agent" {
			phase = p.PhaseTitle
		}
	}
	if strings.Join(logs, "|") != "▸ running dynamic workflow inner|[inner] in|▸ inner done" || phase != "▸ inner" {
		t.Fatalf("logs %v phase %q", logs, phase)
	}
	res = runScript(t, head+`return await workflow('nope')`, sp, Options{Resolve: resolve})
	if !strings.Contains(res.Error, "no workflow with that name") {
		t.Fatalf("res %+v", res)
	}
}

func TestMeta(t *testing.T) {
	m, body, err := ParseMeta(`// c
export const meta = {
  name: 'x', description: "dé", whenToUse: `+"`w`"+`,
  phases: [{title: 'A', detail: 'a'}, {title: 'B', model: 'm'}, 3],
};
return 1`, true)
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "x" || m.Description != "dé" || m.WhenToUse != "w" || len(m.Phases) != 2 || m.Phases[1].Model != "m" || body != "return 1" {
		t.Fatalf("%+v %q", m, body)
	}
	for src, want := range map[string]string{
		"const x = 1":                                     "`export const meta = { name, description, phases }` must be the FIRST statement in the script",
		"export const meta = {name: ''}":                  "meta.name must be a non-empty string",
		"export const meta = {name: 'a'}":                 "meta.description must be a non-empty string",
		"export const meta = {name: x, description: 'd'}": "meta must be a pure literal: non-literal node type in meta: Identifier",
		"export const meta = {name: 'a', description: 'd'}\nconst y: number = 1": "Script parse error: ",
	} {
		_, _, err := ParseMeta(src, true)
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Fatalf("%q: %v", src, err)
		}
	}
	_, _, err = ParseMeta("export const meta = {name: 'a', description: 'd'}\nconst y: number = 1", true)
	if !strings.HasSuffix(err.Error(), ParseHint) || !strings.Contains(err.Error(), "\n\nconst y: number = 1\n") {
		t.Fatalf("parse error %q", err)
	}
}

func TestNamedDiscovery(t *testing.T) {
	cfg, ws := t.TempDir(), t.TempDir()
	write := func(dir, name, body string) {
		_ = os.MkdirAll(dir, 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(cfg, "workflows"), "a.js", "export const meta = {name: 'alpha', description: 'user'}\nreturn 1")
	write(filepath.Join(ws, ".sxh", "workflows"), "a.js", "export const meta = {name: 'alpha', description: 'project'}\nreturn 2")
	write(filepath.Join(ws, ".claude", "workflows"), "b.js", "export const meta = {name: 'beta', description: 'cc'}\nreturn 3")
	write(filepath.Join(ws, ".sxh", "workflows"), "bad.js", "const x = 1")
	write(filepath.Join(ws, ".sxh", "workflows"), "c.ts", "x")
	list, d := Discover(cfg, ws, true, true)
	if got := strings.Join(Names(list), ","); got != "deep-research,alpha,beta" {
		t.Fatalf("names %s", got)
	}
	if a, _ := Find(list, "alpha"); a.Description != "project" || a.Source != "projectSettings" {
		t.Fatalf("alpha %+v", a)
	}
	if d.SkippedInvalidMeta != 1 || d.NearMissExt != 1 {
		t.Fatalf("discovery %+v", d)
	}
	list, _ = Discover(cfg, ws, false, true)
	if a, _ := Find(list, "alpha"); a.Description != "user" {
		t.Fatalf("untrusted alpha %+v", a)
	}
	dr, ok := Find(list, "deep-research")
	if !ok || !dr.DisableModelInvocation || len(dr.Phases) != 5 || !ValidScript(dr.Script) {
		t.Fatalf("deep-research %+v", dr.Phases)
	}
}

func TestTexts(t *testing.T) {
	if got := SizeGuideline("medium", true); got != `This session has the default workflow size guideline: medium — keep workflows under 10 agents. This is a guideline, not a hard limit — follow it unless the user's prompt calls for a different scale. The user can raise or remove it with "Dynamic workflow size" in /config.` {
		t.Fatalf("size %q", got)
	}
	if SizeGuideline("unrestricted", false) != "" {
		t.Fatal("unrestricted")
	}
	for in, want := range map[string]bool{"ultracode fix it": true, "use ULTRACODE.": true, "/ultracode": false, "ultracode-mode": false, "ultracode?": false, "ultracodes": false} {
		if HasKeyword(in) != want {
			t.Fatalf("keyword %q", in)
		}
	}
	if Slug("Count README lines!") != "count-readme-lines" || Slug("**") != "workflow" {
		t.Fatal("slug")
	}
	if !strings.Contains(AuthoringReference(), fmt.Sprintf("capped at %d at a time", Concurrency())) {
		t.Fatal("authoring reference")
	}
	if got := FrameTask("a\nb", false); !strings.HasSuffix(got, "follows:\n  a\n  b") {
		t.Fatalf("frame %q", got)
	}
}
