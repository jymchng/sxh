package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/nouns"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// innerHook stands in for the settings hooks (WorktreeCreate, WorktreeRemove).
type innerHook struct {
	handled bool
	err     error
	calls   []string
}

func (i *innerHook) CreateWorktree(_ context.Context, cwd, name string) (string, bool, error) {
	i.calls = append(i.calls, "create "+name)
	return cwd + "/wt/" + name, i.handled, i.err
}

func (i *innerHook) RemoveWorktree(_ context.Context, _, path string) (bool, error) {
	i.calls = append(i.calls, "remove "+path)
	return i.handled, i.err
}

// vcs.isolate and vcs.release around an agent's worktree: a deny is a
// refusal, a relative path is the cwd's, the settings hooks run
// beneath, and an unhooked event leaves the call to them.
func TestVcsHookEdges(t *testing.T) {
	h := open(t, "ev-iso", map[string]string{"v": `
export const register = (on) => {
  on('vcs.isolate', async ($, e, next) => {
    if (e.name === 'no') return { deny: 'not here' }
    if (e.name === 'rel') return { path: 'rel/dir', vcs: 'git' }
    return next(e)
  })
  on('vcs.release', async ($, e, next) => {
    if (e.name === 'keep') return { kept: 'a plugin keeps it' }
    return next(e)
  })
}`})
	ctx := context.Background()
	inner := &innerHook{handled: true}
	v := &vcsHook{h: h, agentID: "a1", inner: inner}
	if _, handled, err := v.CreateWorktree(ctx, "/w", "no"); !handled || err == nil || err.Error() != "not here" {
		t.Errorf("deny: %v %v", handled, err)
	}
	if p, _, err := v.CreateWorktree(ctx, "/w", "rel"); err != nil || p != "/w/rel/dir" {
		t.Errorf("relative: %q %v", p, err)
	}
	if p, handled, err := v.CreateWorktree(ctx, "/w", "ok"); err != nil || !handled || p != "/w/wt/ok" {
		t.Errorf("inner: %q %v %v", p, handled, err)
	}
	inner.err = errors.New("hook failed")
	if _, handled, err := v.CreateWorktree(ctx, "/w", "bad"); !handled || err == nil || err.Error() != "hook failed" {
		t.Errorf("inner error: %v %v", handled, err)
	}
	if _, err := v.RemoveWorktree(ctx, "/w", "/w/wt/x"); err == nil {
		t.Errorf("remove error passes through")
	}
	inner.err = nil
	if handled, err := v.RemoveWorktree(ctx, "/w", "/w/wt/keep"); !handled || err != nil {
		t.Errorf("kept: %v %v", handled, err)
	}
	if handled, err := v.RemoveWorktree(ctx, "/w", "/w/wt/x"); !handled || err != nil {
		t.Errorf("inner removes: %v %v", handled, err)
	}
	inner.handled = false
	if handled, err := v.RemoveWorktree(ctx, "/w", "/w/wt/y"); handled || err != nil {
		t.Errorf("git removes: %v %v", handled, err)
	}
	// Not under Git, and nothing beneath: GitCore refuses.
	v.inner = nil
	if _, handled, err := v.CreateWorktree(ctx, t.TempDir(), "w9"); !handled || err == nil || err.Error() != "the folder is in no Git working copy" {
		t.Errorf("no git: %v %v", handled, err)
	}

	// A session hooking neither event: the inner hook alone.
	h2 := open(t, "ev-iso2", map[string]string{"v": `export const register = (on) => { on('vcs.status', (_, e, next) => next(e)) }`})
	in2 := &innerHook{handled: true}
	v2 := &vcsHook{h: h2, inner: in2}
	if p, handled, _ := v2.CreateWorktree(ctx, "/w", "x"); !handled || p != "/w/wt/x" {
		t.Errorf("unhooked create: %q %v", p, handled)
	}
	if handled, _ := v2.RemoveWorktree(ctx, "/w", "/p"); !handled {
		t.Errorf("unhooked remove")
	}
	v2.inner = nil
	if _, handled, _ := v2.CreateWorktree(ctx, "/w", "x"); handled {
		t.Errorf("nothing beneath creates")
	}
	if handled, _ := v2.RemoveWorktree(ctx, "/w", "/p"); handled {
		t.Errorf("nothing beneath removes")
	}
	if fmt.Sprint(in2.calls) != "[create x remove /p]" {
		t.Errorf("calls: %v", in2.calls)
	}
}

// Claude Code 2.1.353 (capture mods-vcs-isolate-branch): the `branch` of
// a vcs.isolate answer is told to the agent working in the folder the
// mod made, after its prompt and on every call; not for an agent
// isolated in place, a label that may not be shown, or the folder the
// engine made beneath the hook. A released folder's note goes.
func TestVcsIsolateBranchToldToTheAgent(t *testing.T) {
	h := open(t, "ev-iso-branch", map[string]string{"v": `
export const register = (on) => {
  on('vcs.isolate', async ($, e, next) => {
    if (e.name === 'made') return { path: '/copies/made', vcs: 'acme', branch: 'feat/acme-7' }
    if (e.name === 'place') return { path: e.from, vcs: 'acme', branch: 'cl-12' }
    if (e.name === 'words') return { path: '/copies/words', vcs: 'acme', branch: 'two words' }
    if (e.name === 'none') return { path: '/copies/none', vcs: 'acme' }
    return { ...(await next(e)), branch: 'core-label' }
  })
  on('vcs.release', async ($, e, next) => e.name === 'made2' ? { kept: 'work' } : { isReleased: true })
}`})
	ctx := context.Background()
	v := &vcsHook{h: h, agentID: "a1", inner: &innerHook{handled: true}}
	for _, name := range []string{"made", "place", "words", "none", "core"} {
		if _, _, err := v.CreateWorktree(ctx, "/w", name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	call := func(path string) string {
		req := &providers.Request{Messages: []providers.Message{
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "look"}}},
			{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "ok"}}},
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "more"}}},
		}}
		application.ModsIsolationNoteForTest(req, path)
		application.ModsIsolationNoteForTest(req, path) // a second call adds nothing
		var out []string
		for _, m := range req.Messages {
			for _, b := range m.Blocks {
				out = append(out, b.(providers.TextBlock).Text)
			}
		}
		return strings.Join(out, " | ")
	}
	const note = `Note: the worktree you were started in was already given acme branch or label "feat/acme-7".`
	if got := call("/copies/made"); got != "look | "+note+" | ok | more" {
		t.Errorf("a mod-made folder: %s", got)
	}
	for _, p := range []string{"/w", "/copies/words", "/copies/none", "/w/wt/core"} {
		if got := call(p); got != "look | ok | more" {
			t.Errorf("%s: %s", p, got)
		}
	}
	if _, err := v.RemoveWorktree(ctx, "/w", "/copies/made"); err != nil {
		t.Fatal(err)
	}
	if got := call("/copies/made"); got != "look | ok | more" {
		t.Errorf("after release: %s", got)
	}
}

// Claude Code 2.1.353 (claude-code.d.ts, vcs.diff): /diff raises vcs.diff
// "of any but the Git repository the session started in", under the
// system vcs.detect names.
func TestVcsDiffNotRaisedForTheSessionsOwnGitRepository(t *testing.T) {
	h := open(t, "ev-diff-own", map[string]string{"v": `
export const register = (on) => {
  on('vcs.detect', ($, e, next) => e.path.endsWith('/acme') ? { vcs: 'acme', root: e.path } : next(e))
  on('vcs.diff', ($, e) => ({ unknown: 'heard ' + e.vcs }))
}`})
	ctx := context.Background()
	own, other := h.Session().Cwd, t.TempDir()
	for _, dir := range []string{own, other} {
		if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
			t.Skipf("git init: %v %s", err, out)
		}
	}
	sub := filepath.Join(own, "acme")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	core := func(context.Context) (workspace.DiffResult, error) {
		return workspace.DiffResult{IsRepo: true, Diff: "core\n"}, nil
	}
	if d, _ := modsGitDiff(ctx, "ev-diff-own", own, workspace.DiffOptions{}, core); d.Diff != "core\n" || d.Reason != "" {
		t.Errorf("the session's own Git repository: %+v", d)
	}
	if d, _ := modsGitDiff(ctx, "ev-diff-own", other, workspace.DiffOptions{}, core); d.Reason != "heard git" {
		t.Errorf("another Git repository: %+v", d)
	}
	if d, _ := modsGitDiff(ctx, "ev-diff-own", sub, workspace.DiffOptions{}, core); d.Reason != "heard acme" {
		t.Errorf("another system in the session's folder: %+v", d)
	}
}

// vcs.detect answering null makes the workspace no repository; vcs.diff
// answering unknown, a rename, a commit base or a whole patch reads back.
func TestVcsDiffEdges(t *testing.T) {
	open(t, "ev-diff", map[string]string{"v": `
export const register = (on) => {
  on('vcs.detect', ($, e) => e.path.endsWith('/none') ? null : { vcs: 'git', root: e.path })
  on('vcs.diff', async ($, e, next) => {
    if (e.path.endsWith('/unknown')) return { unknown: null }
    if (e.path.endsWith('/why')) return { unknown: 'a plugin says no' }
    if (e.path.endsWith('/core')) return next(e)
    if (e.path.endsWith('/fail')) throw new Error('boom')
    return { base: e.base === 'default' ? 'origin/main' : 'abcdef0123', patch: 'whole\n', files: [{ path: 'b', renamedFrom: 'a', added: 1, removed: 2, isBinary: false, isUntracked: false }] }
  })
}`})
	ctx := context.Background()
	calls := 0
	core := func(context.Context) (workspace.DiffResult, error) {
		calls++
		return workspace.DiffResult{IsRepo: true, Base: "HEAD", Files: []workspace.DiffFile{{Path: "x", OrigPath: "y", Added: 3}}, Diff: "+x\n"}, nil
	}
	if d, _ := modsGitDiff(ctx, "ev-diff", "/r/none", workspace.DiffOptions{}, core); d.IsRepo || d.Reason != "the workspace is not a git repository" {
		t.Errorf("detect null: %+v", d)
	}
	if d, _ := modsGitDiff(ctx, "ev-diff", "/r/unknown", workspace.DiffOptions{}, core); d.IsRepo || d.Reason != "a plugin knows no diff for this working copy" {
		t.Errorf("unknown: %+v", d)
	}
	if d, _ := modsGitDiff(ctx, "ev-diff", "/r/why", workspace.DiffOptions{}, core); d.Reason != "a plugin says no" {
		t.Errorf("unknown why: %+v", d)
	}
	d, _ := modsGitDiff(ctx, "ev-diff", "/r/x", workspace.DiffOptions{Path: "b", StatOnly: true}, core)
	if !d.IsRepo || d.Base != "" || d.Diff != "whole\n" || len(d.Files) != 1 || d.Files[0].OrigPath != "a" || d.Files[0].Removed != 2 {
		t.Errorf("commit base: %+v", d)
	}
	if d, _ := modsGitDiff(ctx, "ev-diff", "/r/x", workspace.DiffOptions{Branch: true}, core); d.Base != "origin/main" {
		t.Errorf("branch base: %+v", d)
	}
	calls = 0
	if d, _ := modsGitDiff(ctx, "ev-diff", "/r/core", workspace.DiffOptions{}, core); d.Diff != "+x\n" || d.Files[0].OrigPath != "y" || calls != 1 {
		t.Errorf("core through: %+v calls=%d", d, calls)
	}
	calls = 0
	if d, _ := modsGitDiff(ctx, "ev-diff", "/r/fail", workspace.DiffOptions{}, core); d.Diff != "+x\n" || calls != 1 {
		t.Errorf("a failed hook falls back to core: %+v calls=%d", d, calls)
	}
	bad := errors.New("git broke")
	if _, err := modsGitDiff(ctx, "ev-diff", "/r/core", workspace.DiffOptions{}, func(context.Context) (workspace.DiffResult, error) {
		return workspace.DiffResult{}, bad
	}); !errors.Is(err, bad) {
		t.Errorf("core error: %v", err)
	}
	// Core outside a repository, as VcsDiffResult.
	if v := diffValue(workspace.DiffResult{Reason: "no repo"}); jsrt.StringField(v, "unknown") != "no repo" {
		t.Errorf("diffValue: %v", v)
	}
	// No hooks in the session: core alone.
	if d, _ := modsGitDiff(ctx, "nobody", "/r", workspace.DiffOptions{}, core); d.Diff != "+x\n" {
		t.Errorf("no host: %+v", d)
	}
	for s, want := range map[string]bool{"abcdef0": true, "abc": false, "main-123": false, "0123456789abcdef": true} {
		if isRevision(s) != want {
			t.Errorf("isRevision(%q)", s)
		}
	}
}

func TestVcsStatusEdges(t *testing.T) {
	open(t, "ev-st", map[string]string{"v": `
export const register = (on) => {
  on('vcs.status', async ($, e, next) => {
    if (e.path.endsWith('/unknown')) return { changes: [], unpublished: 0, unknown: 'not mine' }
    if (e.path.endsWith('/core')) { const r = await next(e); return { ...r, changes: [...r.changes, { path: 'n', state: 'added' }] } }
    if (e.path.endsWith('/fail')) throw new Error('boom')
    return { changes: ['u:untracked', 'c:conflict', 'a:added', 'd:deleted', 'm:modified'].map((s) => ({ path: s.split(':')[0], state: s.split(':')[1] })), unpublished: 4 }
  })
}`})
	ctx := context.Background()
	calls := 0
	core := func(context.Context) (workspace.StatusResult, error) {
		calls++
		return workspace.StatusResult{IsRepo: true, Branch: "main", HasUpstream: true, Ahead: 1, Entries: []workspace.StatusEntry{
			{Path: "u", Untracked: true}, {Path: "c", Unmerged: true}, {Path: "a", Index: "A"}, {Path: "r", Index: "R"}, {Path: "d", Worktree: "D"}, {Path: "m", Worktree: "M"},
		}}, nil
	}
	st, _ := modsGitStatus(ctx, "ev-st", "/r/x", core)
	var got []string
	for _, e := range st.Entries {
		got = append(got, fmt.Sprintf("%s:%s%s:%v%v", e.Path, e.Index, e.Worktree, e.Untracked, e.Unmerged))
	}
	if strings.Join(got, " ") != "u:??:truefalse c:UU:falsetrue a:A.:falsefalse d:.D:falsefalse m:.M:falsefalse" || st.Ahead != 4 || st.Branch != "main" || calls != 1 {
		t.Errorf("answer in Git's place: %v %+v calls=%d", got, st, calls)
	}
	if st, _ := modsGitStatus(ctx, "ev-st", "/r/unknown", core); st.IsRepo || st.Reason != "not mine" {
		t.Errorf("unknown: %+v", st)
	}
	st, _ = modsGitStatus(ctx, "ev-st", "/r/core", core)
	if len(st.Entries) != 7 || st.Entries[3].Index != "A" || st.Entries[6].Path != "n" {
		t.Errorf("core states round-trip: %+v", st.Entries)
	}
	calls = 0
	if st, _ := modsGitStatus(ctx, "ev-st", "/r/fail", core); len(st.Entries) != 6 || calls != 1 {
		t.Errorf("failed hook: %+v", st)
	}
	if st, _ := modsGitStatus(ctx, "ev-st", "/r/core", func(context.Context) (workspace.StatusResult, error) {
		return workspace.StatusResult{Reason: "not a repo"}, nil
	}); st.IsRepo {
		t.Errorf("not a repo: %+v", st)
	}
	bad := errors.New("git broke")
	if _, err := modsGitStatus(ctx, "ev-st", "/r/core", func(context.Context) (workspace.StatusResult, error) {
		return workspace.StatusResult{}, bad
	}); !errors.Is(err, bad) {
		t.Errorf("core error: %v", err)
	}
	if st, _ := modsGitStatus(ctx, "", "/r", core); st.Branch != "main" {
		t.Errorf("no session: %+v", st)
	}
}

// What a tool.call answer becomes for the model.
func TestResultFromEdges(t *testing.T) {
	runs := &coreRuns{}
	obj := func(kv ...any) host.Value { return jsrt.NewObject(kv...) }
	// A deny before anything ran: a tool_use_error, not run.
	r := resultFrom("Bash", obj("deny", "no"), runs, nil)
	if r.Output != "<tool_use_error>no</tool_use_error>" || !r.NotRun || !r.IsError {
		t.Errorf("deny: %+v", r)
	}
	// A deny after core ran: the result withheld.
	ref := runs.add(tools.Result{Output: "secret", Data: map[string]any{"k": 1}})
	r = resultFrom("Bash", obj("deny", "hidden"), runs, nil)
	if r.Output != "Bash ran, and a plugin withheld its result: hidden" || !r.IsError || r.NotRun || r.Data == nil {
		t.Errorf("withheld: %+v", r)
	}
	// A ref with a replaced text; context as a system reminder.
	r = resultFrom("Bash", obj("ref", float64(ref), "text", "redacted", "context", []any{"one", "", 3.0, "two"}), runs, nil)
	if r.Output != "redacted" || r.Followup != "<system-reminder>\none\ntwo\n</system-reminder>" {
		t.Errorf("ref: %+v", r)
	}
	// A result of its own: text, error, content blocks.
	r = resultFrom("Bash", obj("result", jsrt.Undefined{}, "text", "plain", "isError", true), runs, nil)
	if r.Output != "plain" || !r.IsError {
		t.Errorf("text: %+v", r)
	}
	blocks := []any{obj("type", "text", "text", "a"), obj("type", "image", "source", obj("media_type", "image/png", "data", "QQ==")), obj("type", "other"), obj("type", "text", "text", "b")}
	r = resultFrom("Bash", obj("content", blocks), runs, nil)
	if r.Output != "a\nb" || len(r.Parts) != 3 || r.Parts[1].MediaType != "image/png" || r.Parts[1].Data != "QQ==" {
		t.Errorf("content: %+v", r)
	}
	many := make([]any, 120)
	for i := range many {
		many[i] = obj("type", "text", "text", "x")
	}
	if parts, _ := partsOf(many); len(parts) != 100 {
		t.Errorf("parts capped at 100: %d", len(parts))
	}
	if _, ok := runs.get(99); ok {
		t.Errorf("unknown ref")
	}
}

func TestValidatorsAndClip(t *testing.T) {
	obj := func(kv ...any) host.Value { return jsrt.NewObject(kv...) }
	for _, c := range []struct {
		v    host.Value
		want string
	}{
		{"x", "not an object"},
		{obj("deny", 3.0), "deny is not a string"},
		{obj("deny", "ok"), ""},
		{obj("context", "x"), "context is not a list of strings"},
		{obj("context", []any{1.0}), "context is not a list of strings"},
		{obj("context", []any{"a"}), ""},
	} {
		err := validateToolResult(c.v)
		if got := fmt.Sprint(err); c.want == "" && err != nil || c.want != "" && got != c.want {
			t.Errorf("validateToolResult(%v) = %v, want %q", c.v, err, c.want)
		}
	}
	if validateDecision(obj("decision", "ask")) != nil || fmt.Sprint(validateDecision(obj("decision", "maybe"))) != "decision is not allow, ask or deny" {
		t.Errorf("validateDecision")
	}
	if clipUTF16("abc", 5) != "abc" || clipUTF16("abcdef", 3) != "abc… [truncated]" || clipUTF16("a😀b", 2) != "a… [truncated]" {
		t.Errorf("clip: %q %q", clipUTF16("abcdef", 3), clipUTF16("a😀b", 2))
	}
}

// A mod's tool as the engine lists it: the definition, the prompt's
// title, the failed call no hook answered, the provider.
func TestModToolDefinitionEdges(t *testing.T) {
	h := open(t, "ev-def", map[string]string{"mk": `
export const register = (on) => {
  on('session.start', async ($, e, next) => {
    await $.tool.register({ name: 'plain', description: 'x'.repeat(5000), isConcurrencySafe: true, isDeferred: false })
    await $.tool.register({ name: 'titled', title: 'Nice', description: 'd', inputSchema: { type: 'object', properties: { a: { type: 'string' } } }, isDeferred: true })
    return next(e)
  })
}`})
	list := nouns.ModTools(h)
	if len(list) != 2 {
		t.Fatalf("tools: %v", list)
	}
	by := map[string]*modTool{}
	for _, rt := range list {
		by[rt.Short] = &modTool{t: rt}
	}
	d := by["plain"].Definition()
	if string(d.InputSchema) != `{"type":"object"}` || !d.ConcurrencySafe || !strings.HasSuffix(d.Description, "… [truncated]") || len(d.Description) != DescriptionLimit+len("… [truncated]") {
		t.Errorf("plain: %s %v %d", d.InputSchema, d.ConcurrencySafe, len(d.Description))
	}
	if s := by["plain"].Summary(json.RawMessage(`{}`)); s != "mk — plain (MCP)" {
		t.Errorf("summary: %q", s)
	}
	if s := by["titled"].Summary(json.RawMessage(`{"a":"1"}`)); s != `mk — Nice (MCP) {"a":"1"}` {
		t.Errorf("titled summary: %q", s)
	}
	res, _ := by["plain"].Execute(context.Background(), nil)
	if !res.IsError || !strings.Contains(res.Output, "no hook answered this call") {
		t.Errorf("execute: %+v", res)
	}
	if p := provider(h, "mcp__mk__plain"); jsrt.StringField(p, "plugin") != "mk" || jsrt.StringField(p, "tier") != "user" {
		t.Errorf("provider mod: %v", p)
	}
	if p := provider(h, "mcp__srv__x"); jsrt.StringField(p, "plugin") != "mcp:srv" {
		t.Errorf("provider mcp: %v", p)
	}
	if def, decided := modsDeferral("ev-def", "mcp__mk__titled"); !def || !decided {
		t.Errorf("deferral titled")
	}
	if def, decided := modsDeferral("ev-def", "mcp__mk__plain"); def || !decided {
		t.Errorf("deferral plain")
	}
	if _, decided := modsDeferral("ev-def", "Read"); decided {
		t.Errorf("deferral built-in")
	}
	info := ToolInfo(h, tools.Definition{Name: "Grep", Description: "g", InputSchema: json.RawMessage(`{"type":"object"}`), Effects: []tools.Effect{tools.EffectRead}, ConcurrencySafe: true, Deferred: true})
	b, _ := json.Marshal(info)
	if string(b) != `{"name":"Grep","description":"g","mcp":false,"inputSchema":{"type":"object"},"isReadOnly":true,"isConcurrencySafe":true,"isDeferred":true}` {
		t.Errorf("ToolInfo: %s", b)
	}
	if info := ToolInfo(h, tools.Definition{Name: "mcp__mk__plain"}); jsrt.StringField(info, "name") != "mcp__mk__plain" {
		t.Errorf("ToolInfo mod: %v", info)
	}
}

// command.run around a typed command: a deny, a rewrite of the args
// core runs with, context notes, a failing core; command.describe
// relabels, hides and gives a hint; the engine's list marks sources.
func TestCommandEdges(t *testing.T) {
	open(t, "ev-cmd2", map[string]string{"c": `
export const register = (on) => {
  on('session.start', async ($, e, next) => {
    await $.command.register({ name: 'mine', description: 'Mine', argumentHint: '<x>', aliases: ['m', 3], immediate: true, isHidden: false })
    return next(e)
  })
  on('command.run', async ($, e, next) => {
    if (e.command === 'stop') return { deny: 'not now' }
    if (e.command === 'note') return { text: 'noted', context: ['c1', '', 2], isTextDisplayOnly: true }
    if (e.command === 'bad') return { text: 5 }
    return next({ ...e, args: e.args + '!' })
  })
  on('command.describe', ($, e) => {
    if (e.command === 'hide') return { description: e.description, isHidden: true }
    if (e.command === 'bad') return { description: 3 }
    return { description: e.description + ' (' + e.provider.plugin + ')', argumentHint: '<arg>' }
  })
}`})
	ctx := context.Background()
	core := func(_ context.Context, args string) error {
		if args == "fail!" {
			return errors.New("core failed")
		}
		return nil
	}
	if out, answered, err := modsCommandRun(ctx, "ev-cmd2", "stop", "", core); out != "c: not now" || !answered || err != nil {
		t.Errorf("deny: %q %v %v", out, answered, err)
	}
	if out, answered, err := modsCommandRun(ctx, "ev-cmd2", "note", "", core); out != "c: noted" || !answered || err != nil {
		t.Errorf("note: %q %v %v", out, answered, err)
	}
	if _, _, err := modsCommandRun(ctx, "ev-cmd2", "review", "fail", core); err == nil || err.Error() != "core failed" {
		t.Errorf("core error: %v", err)
	}
	if out, answered, err := modsCommandRun(ctx, "ev-cmd2", "review", "ok", core); out != "" || answered || err != nil {
		t.Errorf("core ran: %q %v %v", out, answered, err)
	}
	// A bad answer is dropped as no answer: core's run stands.
	if _, answered, err := modsCommandRun(ctx, "ev-cmd2", "bad", "", core); answered || err != nil {
		t.Errorf("bad answer: %v %v", answered, err)
	}
	// The mod's own command no hook answers.
	if out, answered, _ := modsCommandRun(ctx, "ev-cmd2", "mine", "", core); !answered || !strings.Contains(out, "registered /mine but no answer came back") {
		t.Errorf("mine: %q %v", out, answered)
	}
	// No host: core alone.
	if _, answered, err := modsCommandRun(ctx, "nobody", "x", "fail!", core); answered || err == nil {
		t.Errorf("no host: %v %v", answered, err)
	}
	if !commandRunHooked(ctx, "ev-cmd2") || commandRunHooked(ctx, "nobody") {
		t.Errorf("commandRunHooked")
	}
	list := modsCommands(ctx, "ev-cmd2")
	if len(list) != 1 || list[0].ArgumentHint != "<x>" || fmt.Sprint(list[0].Aliases) != "[m]" || !list[0].Immediate || list[0].Hidden {
		t.Errorf("commands: %+v", list)
	}
	d := modsDescribe(ctx, "ev-cmd2", []extensions.CommandDescription{
		{Name: "mine", Description: "Mine", Plugin: "c", ArgumentHint: "<x>"},
		{Name: "hide", Description: "H"},
		{Name: "bad", Description: "B"},
		{Name: "review", Description: "R"},
	})
	if d[0].Description != "Mine (c)" || d[0].ArgumentHint != "<arg>" || !d[1].Hidden || d[2].Description != "B" || d[3].Description != "R (engine)" {
		t.Errorf("describe: %+v", d)
	}

	// The engine's list: sources, plugins, the mod's own and hidden left out.
	old := extensions.SessionCommands
	t.Cleanup(func() { extensions.SessionCommands = old })
	extensions.SessionCommands = func(context.Context, string) ([]extensions.CommandDescription, error) {
		return []extensions.CommandDescription{{Name: "review", Description: "R"}, {Name: "mine"}, {Name: "gone", Hidden: true},
			{Name: "p:cmd", Plugin: "p"}, {Name: "mcp__srv:prompt"}}, nil
	}
	g := &engine{}
	cmds, err := g.Commands(ctx, "ev-cmd2")
	b, _ := json.Marshal(cmds)
	if err != nil || string(b) != `[{"name":"review","description":"R","source":"custom"},{"name":"p:cmd","description":"","source":"plugin","plugin":"p"},{"name":"mcp__srv:prompt","description":"","source":"mcp"}]` {
		t.Errorf("Commands: %s %v", b, err)
	}
	extensions.SessionCommands = func(context.Context, string) ([]extensions.CommandDescription, error) {
		return nil, errors.New("list failed")
	}
	if _, err := g.Commands(ctx, "ev-cmd2"); err == nil {
		t.Errorf("Commands error")
	}
	extensions.SessionCommands = nil
	if cmds, err := g.Commands(ctx, "ev-cmd2"); cmds != nil || err != nil {
		t.Errorf("no seam: %v %v", cmds, err)
	}
	// A built-in with no terminal attached, and with no host.
	for _, sid := range []string{"ev-cmd2", "nobody"} {
		_, err := g.RunCommand(ctx, sid, jsrt.NewObject("command", "compact", "args", "", "origin", jsrt.NewObject("kind", "plugin", "name", "c")))
		if err == nil || err.Error() != "/compact is a built-in the terminal runs, and no terminal is attached" {
			t.Errorf("built-in %s: %v", sid, err)
		}
	}
}

// ToolSpec.isDestructive (claude-code.d.ts: "Claude's call asks unless a
// rule or the mode allows it"): a mod's tool is never read-only to the
// permission check, with or without the mark, so its call asks.
func TestModToolDestructiveAsks(t *testing.T) {
	for _, spec := range []*jsrt.Object{
		jsrt.NewObject("description", "d", "isDestructive", true),
		jsrt.NewObject("description", "d", "isDestructive", true, "isReadOnly", true),
	} {
		d := (&modTool{t: nouns.RegisteredTool{Name: "mcp__p__wipe", Short: "wipe", Plugin: "p", Spec: spec}}).Definition()
		if readOnly(d.Effects) || len(d.Effects) == 0 {
			t.Errorf("effects %v: the call would not ask", d.Effects)
		}
	}
}
