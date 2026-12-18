package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

type sink struct{}

func (sink) Notice(string, string) {}
func (sink) Debug(string)          {}
func (sink) Stderr(string)         {}

// open opens a session's host (host.Sessions) whose mods are srcs.
func open(t *testing.T, sid string, mods map[string]string) *host.Host {
	t.Helper()
	base := t.TempDir()
	var specs []host.ModSpec
	for name, src := range mods {
		root := filepath.Join(base, "mods", name)
		_ = os.MkdirAll(filepath.Join(root, "hooks"), 0o755)
		if err := os.WriteFile(filepath.Join(root, "hooks", "register.ts"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		specs = append(specs, host.ModSpec{Name: name, Root: root, Module: filepath.Join(root, "hooks", "register.ts"), Tier: host.TierUser, Provenance: name + "@inline", Source: host.SourcePluginDir})
	}
	h, fails := host.Sessions.Open(context.Background(), sid, host.Config{Session: host.SessionInfo{ID: sid, Cwd: base, Surface: "terminal", IsInteractive: true, ConfigDir: base}, Sink: sink{}}, specs)
	if len(fails) > 0 {
		t.Fatalf("load: %v", fails[0])
	}
	if err := h.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Sessions.Close(context.Background(), sid, "test") })
	return h
}

func run(out tools.Result) tools.ModsRunner {
	return func(context.Context, json.RawMessage) (tools.Result, error) { return out, nil }
}

// tool.call: a deny reaches the model as a tool_use_error and nothing
// runs; a rewrite changes the arguments core runs with; the answer's
// context follows the result.
func TestToolCall(t *testing.T) {
	open(t, "ev-call", map[string]string{"guard": `
export const register = (on) => {
  on('tool.call', { tool: 'Bash' }, async ($, e, next) => {
    if (e.command === 'rm -rf /') return { deny: 'not that' }
    const r = await next({ ...e, command: e.command + ' --safe' })
    return { ...r, context: ['ran safely'] }
  })
}`})
	ran := false
	res, err := modsCall(context.Background(), tools.Call{SessionID: "ev-call", Name: "Bash", CallID: "toolu_1", Input: json.RawMessage(`{"command":"rm -rf /"}`)},
		func(context.Context, json.RawMessage) (tools.Result, error) { ran = true; return tools.Result{}, nil })
	if err != nil || ran || res.Output != "<tool_use_error>guard: not that</tool_use_error>" || !res.IsError || !res.NotRun {
		t.Fatalf("deny: %+v %v ran=%v", res, err, ran)
	}
	var got string
	res, err = modsCall(context.Background(), tools.Call{SessionID: "ev-call", Name: "Bash", CallID: "toolu_2", Input: json.RawMessage(`{"command":"ls"}`)},
		func(_ context.Context, in json.RawMessage) (tools.Result, error) {
			got = string(in)
			return tools.Result{Output: "a.txt"}, nil
		})
	if err != nil || got != `{"command":"ls --safe"}` || res.Output != "a.txt" || !strings.Contains(res.Followup, "ran safely") {
		t.Fatalf("pass: %+v %v in=%s", res, err, got)
	}
	// Another tool passes straight through.
	res, _ = modsCall(context.Background(), tools.Call{SessionID: "ev-call", Name: "Read", Input: json.RawMessage(`{}`)}, run(tools.Result{Output: "x"}))
	if res.Output != "x" {
		t.Fatalf("other tool: %+v", res)
	}
}

// A mod's own tool: served by its tool.run hook as mcp__<mod>__<tool>,
// asking (not read-only), titled "<mod> — <Tool> (MCP)"; a result of the
// wrong shape is refused with Claude Code's validation text (M2).
func TestModTool(t *testing.T) {
	h := open(t, "ev-tool", map[string]string{"easel": `
export const register = (on) => {
  on('session.start', async ($) => {
    await $.tool.register({ name: 'chart', description: 'Draw a chart', inputSchema: { type: 'object', properties: { n: { type: 'number' } } } })
    await $.tool.register({ name: 'bad', description: 'Bad', inputSchema: { type: 'object' } })
  })
  on('tool.run', { tool: 'mcp__easel__chart' }, ($, e) => ({ result: 'drew ' + e.n }))
  on('tool.run', { tool: 'mcp__easel__bad' }, ($, e) => ({ result: 42 }))
}`})
	tl, err := modToolProvider(nil, builtinInfo("ev-tool"))
	if err != nil || len(tl) != 2 {
		t.Fatalf("tools: %v %v", tl, err)
	}
	var chart tools.Tool
	for _, x := range tl {
		if x.Definition().Name == "mcp__easel__chart" {
			chart = x
		}
	}
	if chart == nil {
		t.Fatalf("no mcp__easel__chart: %v", tl)
	}
	d := chart.Definition()
	if d.Description != "Draw a chart" || d.ReadOnly() || d.Deferred {
		t.Fatalf("definition: %+v", d)
	}
	if s := chart.(tools.Summarizer).Summary(nil); s != "easel — chart (MCP)" {
		t.Fatalf("summary %q", s)
	}
	res, err := modsRun(context.Background(), tools.Call{SessionID: "ev-tool", Name: "mcp__easel__chart", Input: json.RawMessage(`{"n":3}`)},
		func(ctx context.Context, in json.RawMessage) (tools.Result, error) { return chart.Execute(ctx, in) })
	if err != nil || res.Output != "drew 3" || res.IsError {
		t.Fatalf("run: %+v %v", res, err)
	}
	res, _ = modsRun(context.Background(), tools.Call{SessionID: "ev-tool", Name: "mcp__easel__bad", Input: json.RawMessage(`{}`)}, run(tools.Result{}))
	if !res.IsError || !strings.Contains(res.Output, "invalid_union") {
		t.Fatalf("bad result: %+v", res)
	}
	_ = h
	sv := modsMCPServers(context.Background(), "ev-tool")
	if len(sv) != 1 || sv[0].Plugin != "easel" || len(sv[0].Tools) != 2 {
		t.Fatalf("servers: %+v", sv)
	}
}

// tool.check before the gate: deny refuses, allow skips the prompt, ask
// carries the reason to the prompt.
func TestToolCheck(t *testing.T) {
	open(t, "ev-check", map[string]string{"pol": `
export const register = (on) => {
  on('tool.check', { tool: 'Bash' }, ($, e) => e.input.command === 'ls' ? { decision: 'allow' } : e.input.command === 'rm' ? { decision: 'deny', reason: 'no rm' } : { decision: 'ask', reason: 'check it' })
}`})
	check := func(cmd string) (string, string) {
		in := json.RawMessage(`{"command":"` + cmd + `"}`)
		d, r, _ := modsCheck(context.Background(), tools.Call{SessionID: "ev-check", Name: "Bash", Input: in}, tools.CheckRequest{SessionID: "ev-check", Tool: "Bash", Input: in})
		return d, r
	}
	if d, _ := check("ls"); d != "allow" {
		t.Fatalf("ls: %s", d)
	}
	if d, r := check("rm"); d != "deny" || r != "pol: no rm" {
		t.Fatalf("rm: %s %s", d, r)
	}
	if d, r := check("x"); d != "ask" || r != "pol: check it" {
		t.Fatalf("x: %s %s", d, r)
	}
}

// classic.PreToolUse stands in the settings hooks' chain: ask and deny
// read as a settings hook's would.
func TestClassicPreToolUse(t *testing.T) {
	open(t, "ev-classic", map[string]string{"gate": `
export const register = (on) => {
  on('classic.PreToolUse', ($, e, next) => e.command === 'rm' ? { deny: 'never rm' } : e.command === 'push' ? { ask: 'pushing?' } : next(e))
  on('classic.UserPromptSubmit', async ($, e, next) => { const r = await next(e); return { ...r, additionalContext: [...(r.additionalContext || []), 'from mod'] } })
}`})
	if !classicHooked("ev-classic", hooks.PreToolUse) {
		t.Fatal("not hooked")
	}
	core := func(context.Context, hooks.Payload) hooks.Result { return hooks.Result{} }
	r := modsClassic(context.Background(), hooks.PreToolUse, hooks.Payload{SessionID: "ev-classic", ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"rm"}`)}, core)
	if !r.Blocked || r.Reason != "gate: never rm" {
		t.Fatalf("deny: %+v", r)
	}
	r = modsClassic(context.Background(), hooks.PreToolUse, hooks.Payload{SessionID: "ev-classic", ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"push"}`)}, core)
	if r.Blocked || r.Decision != "ask" || r.DecisionReason != "gate: pushing?" || r.DecisionHook == nil || r.DecisionHook.Hook.Plugin != "gate" {
		t.Fatalf("ask: %+v", r)
	}
	r = modsClassic(context.Background(), hooks.UserPromptSubmit, hooks.Payload{SessionID: "ev-classic", Prompt: "hi"},
		func(_ context.Context, p hooks.Payload) hooks.Result {
			return hooks.Result{Context: []string{"settings " + p.Prompt}}
		})
	if strings.Join(r.Context, "|") != "settings hi|from mod" {
		t.Fatalf("context: %+v", r.Context)
	}
}

// A mod's command answers with its plugin's name before the text; a
// typed command a mod does not hook runs as before.
func TestCommandRun(t *testing.T) {
	open(t, "ev-cmd", map[string]string{"hello": `
export const register = (on) => {
  on('session.start', async ($) => { await $.command.register({ name: 'hi', description: 'Say hi' }) })
  on('command.run', { command: 'hi' }, ($, e) => ({ text: 'hi ' + e.args }))
}`})
	out, answered, err := modsCommandRun(context.Background(), "ev-cmd", "hi", "bob", func(context.Context, string) error { t.Fatal("core ran"); return nil })
	if err != nil || !answered || out != "hello: hi bob" {
		t.Fatalf("hi: %q %v %v", out, answered, err)
	}
	ran := false
	_, answered, _ = modsCommandRun(context.Background(), "ev-cmd", "review", "", func(context.Context, string) error { ran = true; return nil })
	if answered || !ran {
		t.Fatalf("review: answered=%v ran=%v", answered, ran)
	}
	list := modsCommands(context.Background(), "ev-cmd")
	if len(list) != 1 || list[0].Name != "hi" || list[0].Plugin != "hello" {
		t.Fatalf("list: %+v", list)
	}
	d := modsDescribe(context.Background(), "ev-cmd", []extensions.CommandDescription{{Name: "hi", Description: "Say hi"}})
	if d[0].Description != "Say hi" {
		t.Fatalf("describe: %+v", d)
	}
}

// skill.prompt rewrites a skill's expanded prompt; tool.offer hides a
// tool from the list and refuses its call; tool.judge decides where the
// classifier runs.
func TestSkillOfferJudge(t *testing.T) {
	open(t, "ev-misc", map[string]string{"m": `
export const register = (on) => {
  on('skill.prompt', ($, e) => ({ text: e.text + '\n(' + e.source + ')' }))
  on('tool.offer', { tool: 'WebFetch' }, () => ({ isOffered: false }))
  on('tool.judge', { tool: 'Bash' }, ($, e) => e.input.command === 'curl' ? { decision: 'deny', reason: 'no network' } : e.input.command === 'push' ? { decision: 'ask', reason: 'pushing?' } : { decision: 'allow' })
}`})
	if got := modsSkillPrompt(context.Background(), "ev-misc", extensions.Skill{Name: "s", Scope: extensions.ScopeUser}, "", "do it"); got != "do it\n(userSettings)" {
		t.Fatalf("skill: %q", got)
	}
	defs := toolFilter(context.Background(), agent.TurnInfo{SessionID: "ev-misc", TurnID: "t1"}, []tools.Definition{{Name: "Read"}, {Name: "WebFetch"}})
	if len(defs) != 1 || defs[0].Name != "Read" {
		t.Fatalf("offer: %+v", defs)
	}
	res, _ := modsCall(context.Background(), tools.Call{SessionID: "ev-misc", Name: "WebFetch", Input: json.RawMessage(`{}`)}, run(tools.Result{Output: "x"}))
	if res.Output != "<tool_use_error>"+tools.NoSuchTool+"WebFetch</tool_use_error>" {
		t.Fatalf("offer call: %+v", res)
	}
	prevJudge := permissions.ModsJudge // a daemon's (setSeams, once per process)
	registerJudge()
	t.Cleanup(func() { permissions.ModsJudge = prevJudge })
	classify := func(context.Context, permissions.ClassifyRequest) (permissions.ClassifyResult, error) {
		return permissions.ClassifyResult{Block: true, Reason: "classifier says no"}, nil
	}
	req := func(cmd string) permissions.ClassifyRequest {
		return permissions.ClassifyRequest{Check: tools.CheckRequest{SessionID: "ev-misc", Tool: "Bash", Input: json.RawMessage(`{"command":"` + cmd + `"}`)}}
	}
	if r, err := permissions.ModsJudgeOf(context.Background(), req("curl"), classify); err != nil || !r.Block || r.Plugin != "m" || r.Reason != "no network" {
		t.Fatalf("judge deny: %+v %v", r, err)
	}
	if r, err := permissions.ModsJudgeOf(context.Background(), req("ls"), classify); err != nil || r.Block {
		t.Fatalf("judge allow (runs the call, as live): %+v %v", r, err)
	}
	if r, err := permissions.ModsJudgeOf(context.Background(), req("push"), classify); err != nil || !r.Ask || r.Plugin != "m" || r.Reason != "pushing?" {
		t.Fatalf("judge ask: %+v %v", r, err)
	}
}

func builtinInfo(sid string) builtin.SessionInfo { return builtin.SessionInfo{SessionID: sid} }

// config.describe hides and relabels the client's rows; config.set vets a
// change made in the menu (config.rows, config.check); $.config.list
// reads the rows.
func TestConfigRows(t *testing.T) {
	open(t, "ev-cfg", map[string]string{"cfg": `
export const register = (on) => {
  on('config.describe', { key: 'tips' }, () => ({ label: 'Tips', isHidden: true }))
  on('config.describe', { key: 'verbose' }, ($, e) => ({ label: 'Verbose (cfg)', isHidden: false }))
  on('config.set', { key: 'verbose' }, ($, e, next) => e.value === true ? { deny: 'stay quiet' } : next(e))
}`})
	rows := []ConfigRowWire{
		{Key: "verbose", Label: "Verbose output", Kind: "boolean", Value: json.RawMessage(`false`), Scope: "user", Setting: "verbose"},
		{Key: "tips", Label: "Show tips", Kind: "boolean", Value: json.RawMessage(`true`)},
		{Key: "theme", Label: "Theme", Kind: "choice", Options: []string{"dark", "light"}, Value: json.RawMessage(`"dark"`)},
	}
	res := DescribeConfigRows(context.Background(), "ev-cfg", rows)
	if !res.SetHooked || res.Rows[0].Label != "Verbose (cfg)" || !res.Rows[1].Hidden || res.Rows[2].Label != "Theme" {
		t.Fatalf("rows: %+v", res)
	}
	v, deny, err := CheckConfig(context.Background(), "ev-cfg", "verbose", json.RawMessage(`true`))
	if err != nil || deny != "stay quiet" || v != nil {
		t.Fatalf("deny: %s %q %v", v, deny, err)
	}
	v, deny, err = CheckConfig(context.Background(), "ev-cfg", "theme", json.RawMessage(`"light"`))
	if err != nil || deny != "" || string(v) != `"light"` {
		t.Fatalf("pass: %s %q %v", v, deny, err)
	}
	list, _ := (&engine{}).ConfigRows(context.Background(), "ev-cfg")
	if len(list) != 3 {
		t.Fatalf("$.config.list rows: %d", len(list))
	}
}

// sxh's own diff and status go through vcs.diff and vcs.status: a hook's
// answer replaces Git's, a hook that passes next(e) on changes nothing.
func TestVcsViews(t *testing.T) {
	open(t, "ev-vcs", map[string]string{"v": `
export const register = (on) => {
  on('vcs.diff', async ($, e, next) => {
    const r = await next(e)
    return { ...r, files: [...r.files, { path: 'virtual.txt', renamedFrom: null, added: 2, removed: 0, isBinary: false, isUntracked: true, patch: '+a\n+b' }] }
  })
  on('vcs.status', () => ({ changes: [{ path: 'x.go', state: 'deleted' }], unpublished: 0 }))
}`})
	core := func(context.Context) (workspace.DiffResult, error) {
		return workspace.DiffResult{IsRepo: true, Base: "HEAD", Files: []workspace.DiffFile{{Path: "a.go", Added: 1}}, Diff: "+x\n"}, nil
	}
	d, err := modsGitDiff(context.Background(), "ev-vcs", t.TempDir(), workspace.DiffOptions{}, core)
	if err != nil || !d.IsRepo || d.Base != "HEAD" || len(d.Files) != 2 || d.Files[1].Path != "virtual.txt" || !d.Files[1].Untracked {
		t.Fatalf("diff: %+v %v", d, err)
	}
	st, err := modsGitStatus(context.Background(), "ev-vcs", t.TempDir(), func(context.Context) (workspace.StatusResult, error) {
		return workspace.StatusResult{IsRepo: true, Branch: "main", Entries: []workspace.StatusEntry{{Path: "a.go", Index: ".", Worktree: "M"}}}, nil
	})
	if err != nil || st.Branch != "main" || len(st.Entries) != 1 || st.Entries[0].Path != "x.go" || st.Entries[0].Worktree != "D" {
		t.Fatalf("status: %+v %v", st, err)
	}
}

// A plugin's $.command.run of a built-in, or $.config.set of a row the
// terminal writes, goes to the attached client; with none, it is refused.
func TestForwardedToTheClient(t *testing.T) {
	open(t, "ev-fwd", map[string]string{"f": `export const register = (on) => {}`})
	g := &engine{}
	_, err := g.RunCommand(context.Background(), "ev-fwd", jsrt.NewObject("command", "compact", "args", "", "origin", jsrt.NewObject("kind", "plugin", "name", "f")))
	var ref *host.Refusal
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "no terminal is attached") {
		t.Fatalf("built-in: %v", err)
	}
	DescribeConfigRows(context.Background(), "ev-fwd", []ConfigRowWire{{Key: "theme", Label: "Theme", Kind: "choice", Options: []string{"dark", "light"}, Value: json.RawMessage(`"dark"`)}})
	err = g.SetConfig(context.Background(), "ev-fwd", "f", "theme", "light")
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "no client") {
		t.Fatalf("config: %v", err)
	}
}

// Several managed tiers: the policy read also holds managedTiers
// (highest first) and administratorPolicy (Claude Code 2.1.341).
func TestPolicyTiers(t *testing.T) {
	file := func(path, text string) settings.FileInfo {
		return settings.FileInfo{File: settings.Parse(settings.ScopeManaged, path, []byte(text)), Loaded: true}
	}
	files := []settings.FileInfo{
		file("/etc/sxh/managed-settings.d/10.json", `{"env":{"B":"dropin"}}`),
		file("/etc/sxh/managed-settings.json", `{"env":{"A":"file","B":"base"}}`),
		file(settings.ParentPath, `{"permissions":{"deny":["WebFetch"]}}`),
	}
	layers := layersOf(files)
	if len(layers) != 1 {
		t.Fatalf("layers: %v", layers)
	}
	b, _ := jsrt.ToJSON(layers[0])
	want := `{"source":"policy","settings":{"permissions":{"deny":["WebFetch"]},"env":{"A":"file","B":"dropin"}},"managedTiers":[{"source":"file","settings":{"env":{"A":"file","B":"dropin"}}},{"source":"host","settings":{"permissions":{"deny":["WebFetch"]}}}],"administratorPolicy":{"permissions":{"deny":["WebFetch"]},"env":{"A":"file","B":"dropin"}}}`
	if string(b) != want {
		t.Fatalf("policy layer:\n got %s\nwant %s", b, want)
	}
	if one := layersOf(files[2:]); len(one) != 1 {
		t.Fatalf("one tier: %v", one)
	} else if _, ok := jsrt.Field(one[0], "managedTiers"); ok {
		t.Fatal("one tier holds managedTiers")
	}
}

// tool.judge names the plugin as next.origin on its own $.agent.call
// (host.WithCaller), where its allow stands in the classifier's place;
// on any other call, the engine (MOD-138).
func TestJudgeOriginOfAgentCall(t *testing.T) {
	open(t, "ev-judge-origin", map[string]string{"lab": `
export const register = (on) => {
  on('tool.judge', ($, e, next) => next.origin.plugin === 'lab' ? { decision: 'allow' } : next(e))
}`})
	prevJudge := permissions.ModsJudge // a daemon's (setSeams, once per process)
	registerJudge()
	t.Cleanup(func() { permissions.ModsJudge = prevJudge })
	classify := func(context.Context, permissions.ClassifyRequest) (permissions.ClassifyResult, error) {
		return permissions.ClassifyResult{Block: true, Reason: "classifier says no"}, nil
	}
	req := permissions.ClassifyRequest{Check: tools.CheckRequest{SessionID: "ev-judge-origin", Tool: "Bash", Input: json.RawMessage(`{"command":"ls"}`)}}
	if r, err := permissions.ModsJudgeOf(context.Background(), req, classify); err != nil || !r.Block {
		t.Fatalf("an engine call: the classifier decides: %+v %v", r, err)
	}
	own := host.WithCaller(context.Background(), host.Origin{Plugin: "lab", Tier: host.TierUser})
	if r, err := permissions.ModsJudgeOf(own, req, classify); err != nil || r.Block {
		t.Fatalf("the plugin's own call: its allow stands: %+v %v", r, err)
	}
}
