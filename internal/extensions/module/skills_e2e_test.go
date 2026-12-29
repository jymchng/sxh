package extmodule_test

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/providers"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

func skillCall(id, name, arguments string) fake.ToolCall {
	args, _ := json.Marshal(map[string]any{"skill": name, "args": arguments})
	return fake.ToolCall{ID: id, Name: "Skill", Args: args}
}

func skillMap(t *testing.T, e *env, sid string) map[string]client.SkillInfo {
	t.Helper()
	l, err := e.c.SkillsList(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]client.SkillInfo{}
	for _, s := range l.Skills {
		out[s.Name] = s
	}
	return out
}

// pendingApproval waits for the session's pending approval.
func pendingApproval(t *testing.T, e *env, sid string) client.Approval {
	t.Helper()
	var got client.Approval
	waitFor(t, "a pending approval", func() bool {
		l, err := e.c.PermissionList(context.Background(), client.ApprovalListOptions{SessionID: sid, State: "PENDING"})
		if err != nil || len(l) == 0 {
			return false
		}
		got = l[0]
		return true
	})
	return got
}

// TestSkillPaths: a skill with paths is not offered to the model (not
// in the Skills list, not loadable) nor to the user (not in
// commands.list, /name unknown) until a file matching one of its globs
// was read in the session, as Claude Code's conditional skills; the
// session is then told (extensions.reloaded skills_activated). Skills
// of .claude/skills are discovered like .sxh/skills (EXT-04, OWN-063).
func TestSkillPaths(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/always/SKILL.md":         "---\ndescription: Always offered.\n---\nALWAYS-BODY\n",
		".claude/skills/gostyle/SKILL.md":  "---\ndescription: Go style rules.\npaths: [\"**/*.go\", \"go.mod\"]\n---\nGOSTYLE-BODY\n",
		".sxh/skills/docs/SKILL.md":        "---\ndescription: Docs rules.\npaths: docs/**\n---\nDOCS-BODY\n",
		"cmd/main.go":                      "package main\n",
		"README.md":                        "hello\n",
		".sxh/skills/docs/reference/x.txt": "x\n",
	}, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	r := watchReloads(t, e, sid)
	listed := func(name string) bool {
		_, ok := commandByName(t, e, sid, name)
		return ok
	}
	if !listed("always") || listed("gostyle") || listed("docs") {
		t.Fatal("commands.list before any matching file: want always only")
	}
	if _, err := e.c.CommandsRender(ctx, sid, "docs", ""); rpcCode(err) == 0 {
		t.Fatal("an inactive paths skill rendered")
	}

	sk := skillMap(t, e, sid)
	if g := sk["gostyle"]; g.Active || strings.Join(g.Paths, ",") != "**/*.go,go.mod" || g.Scope != "project" {
		t.Fatalf("gostyle = %+v", g)
	}
	if !sk["always"].Active || sk["docs"].Active {
		t.Fatalf("active flags: %+v", sk)
	}

	read := func(p string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"path": p})
		return b
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "early", Match: "^early$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "gostyle", "")}},
			{Text: []string{"early done"}},
		}},
		{Name: "readme", Match: "^readme$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "r0", Name: "Read", Args: read("README.md")}}},
			{Text: []string{"readme done"}},
		}},
		{Name: "go", Match: "^go$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: read(filepath.Join(e.ws, "cmd", "main.go"))}}},
			{ToolCalls: []fake.ToolCall{skillCall("s2", "gostyle", "")}},
			{Text: []string{"go done"}},
		}},
	}})

	// Before any Go file is in play: not listed, not loadable.
	if tr := e.run(e.c, sid, "early"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("early")
	if len(reqs) != 2 {
		t.Fatalf("early requests = %d", len(reqs))
	}
	if sys := modelContext(reqs[0]); !strings.Contains(sys, "always") || strings.Contains(sys, "gostyle") || strings.Contains(sys, "Docs rules") {
		t.Fatalf("skills offered before any matching file:\n%s", sys)
	}
	if txt := reqText(reqs[1]); !strings.Contains(txt, `Unknown skill: gostyle`) || strings.Contains(txt, "GOSTYLE-BODY") {
		t.Fatalf("inactive skill was loadable: %s", txt)
	}

	// A file that matches no glob changes nothing.
	if tr := e.run(e.c, sid, "readme"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if skillMap(t, e, sid)["gostyle"].Active {
		t.Fatal("README.md activated gostyle")
	}

	// Reading cmd/main.go activates gostyle for the next model call.
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs = e.d.Fake().RequestsFor("go")
	if len(reqs) != 3 {
		t.Fatalf("go requests = %d", len(reqs))
	}
	if strings.Contains(modelContext(reqs[0]), "gostyle") {
		t.Fatal("gostyle offered before the file was read")
	}
	if sys := modelContext(reqs[1]); !strings.Contains(sys, "gostyle") || !strings.Contains(sys, "Go style rules.") || strings.Contains(sys, "Docs rules") {
		t.Fatalf("gostyle not offered after cmd/main.go was read:\n%s", sys)
	}
	if txt := reqText(reqs[2]); !strings.Contains(txt, "GOSTYLE-BODY") {
		t.Fatalf("active skill did not load: %s", txt)
	}
	sk = skillMap(t, e, sid)
	if !sk["gostyle"].Active || sk["docs"].Active {
		t.Fatalf("active flags after the read: %+v", sk)
	}
	r.want(extmodule.ReasonSkillsActivated)
	if !listed("gostyle") || listed("docs") {
		t.Fatal("commands.list after the read: want gostyle, not docs")
	}
	if g, err := e.c.CommandsRender(ctx, sid, "gostyle", ""); err != nil || !strings.Contains(g.Prompt, "GOSTYLE-BODY") {
		t.Fatalf("render gostyle = %+v, %v", g, err)
	}

	// Another session of the workspace starts inactive.
	other := e.session(e.c, "admin")
	if skillMap(t, e, other)["gostyle"].Active {
		t.Fatal("activation leaked into another session")
	}
}

// TestSkillEffort: a skill's effort applies to the model calls of the
// turn after the skill was loaded, and not to the next turn;
// commands.render reports it for a user invocation (EXT-04).
func TestSkillEffort(t *testing.T) {
	t.Parallel()
	yes := true
	e := fullEnv(t, map[string]string{
		"~/skills/deep/SKILL.md":  "---\ndescription: Think hard.\neffort: high\n---\nDEEP-BODY\n",
		"~/skills/bogus/SKILL.md": "---\ndescription: Bad effort.\neffort: enormous\n---\nBOGUS-BODY\n",
	}, func(c *config.Config) {
		p := c.Providers.Registry["fake"]
		p.Models = []config.ModelConfig{{ID: "sxh-fake-1", SupportsEffort: &yes}}
		c.Providers.Registry["fake"] = p
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if _, err := e.c.SessionConfigure(ctx, sid, client.ConfigureOptions{Effort: client.String("low")}); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "deep", Match: "^use deep$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "deep", "")}},
			{Text: []string{"deep done"}},
		}},
		{Name: "bogus", Match: "^use bogus$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s2", "bogus", "")}},
			{Text: []string{"bogus done"}},
		}},
		{Name: "plain", Match: "^plain$", Steps: []fake.ScriptStep{{Text: []string{"plain done"}}}},
	}})
	if tr := e.run(e.c, sid, "use deep"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("deep")
	if len(reqs) != 2 || reqs[0].Effort != "low" || reqs[1].Effort != "high" {
		t.Fatalf("efforts of the deep turn: %d requests, %q then %q", len(reqs), reqs[0].Effort, reqs[len(reqs)-1].Effort)
	}
	if tr := e.run(e.c, sid, "plain"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if reqs := e.d.Fake().RequestsFor("plain"); len(reqs) != 1 || reqs[0].Effort != "low" {
		t.Fatalf("the skill's effort outlived its turn: %+v", reqs)
	}
	// An effort level this daemon does not know is ignored.
	if tr := e.run(e.c, sid, "use bogus"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if reqs := e.d.Fake().RequestsFor("bogus"); len(reqs) != 2 || reqs[1].Effort != "low" {
		t.Fatalf("unknown effort applied: %+v", reqs)
	}

	r, err := e.c.CommandsRender(ctx, sid, "deep", "")
	if err != nil || r.Effort != "high" {
		t.Fatalf("render deep = %+v, %v", r, err)
	}
	if r, err := e.c.CommandsRender(ctx, sid, "bogus", ""); err != nil || r.Effort != "" {
		t.Fatalf("render bogus = %+v, %v", r, err)
	}
	if s := skillMap(t, e, sid)["deep"]; s.Effort != "high" {
		t.Fatalf("skills.list deep = %+v", s)
	}
}

// TestSkillShellExpansions: the "!`cmd`" expansions of a skill run as
// Claude Code 2.1.339 runs them (captured from `claude -p /skill`):
// nobody is asked. A command the session's rules do not allow fails the
// skill with `Shell command permission check failed for pattern
// "<expansion>": <why>`; the skill's allowed-tools allow its own
// commands; a failing command gives `Shell command failed for pattern
// "<expansion>": [stderr]\n<output>` (EXT-04, owner decision 2026-12-09,
// question 8).
func TestSkillShellExpansions(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/stamp/SKILL.md":   "---\ndescription: Stamp.\n---\nResult: !`touch stamp-$0 && echo SHELL-OUT-$0`\nNote: $1\n",
		"~/skills/granted/SKILL.md": "---\ndescription: Granted.\nallowed-tools: Bash(touch:*), Bash(echo:*)\n---\nMade: !`touch granted-$0`\nResult: !`echo SHELL-OUT-$0`\nNote: $1\n",
		"~/skills/failing/SKILL.md": "---\ndescription: Failing.\nallowed-tools: Bash\n---\nOne: !`sh -c 'echo out; echo err >&2; exit 3'`\n",
		"~/skills/silent/SKILL.md":  "---\ndescription: Silent.\nallowed-tools: Bash\n---\nOne: !`sh -c 'exit 1'`\n",
	}, allowSkills)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	made := func(n string) bool {
		_, err := os.Stat(filepath.Join(e.ws, n))
		return err == nil
	}

	// Plain render: nothing runs.
	r, err := e.c.CommandsRender(ctx, sid, "stamp", "a")
	if err != nil || !r.ShellExpansion || !strings.Contains(r.Prompt, "!`touch stamp-a && echo SHELL-OUT-a`") || len(r.ShellRan) != 0 || made("stamp-a") {
		t.Fatalf("plain render = %+v, %v", r, err)
	}

	// Not allowed by the rules: no prompt, the render fails with Claude
	// Code's text and nothing runs.
	_, err = e.c.CommandsRenderWith(ctx, sid, "stamp", "b", client.RenderOptions{RunShell: true})
	if rpcCode(err) != -32002 || !strings.Contains(err.Error(), "Shell command permission check failed for pattern \"!`touch stamp-b && echo SHELL-OUT-b`\": ") || made("stamp-b") {
		t.Fatalf("unallowed render: %v (ran: %v)", err, made("stamp-b"))
	}
	if l, _ := e.c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid, State: "PENDING"}); len(l) != 0 {
		t.Fatalf("a shell expansion raised a prompt: %+v", l)
	}

	// The skill's allowed-tools allow its commands. The second argument
	// carries an expansion of its own, which stays text.
	res, err := e.c.CommandsRenderWith(ctx, sid, "granted", "c '!`touch stamp-evil`'", client.RenderOptions{RunShell: true})
	if err != nil {
		t.Fatal(err)
	}
	if p := res.Prompt; !strings.Contains(p, "Result: SHELL-OUT-c\n") || !strings.Contains(p, "Note: !`touch stamp-evil`") || strings.Contains(p, "touch granted-c") || !strings.Contains(p, "Made: \nResult") {
		t.Fatalf("granted render prompt:\n%s", p)
	}
	if len(res.ShellRan) != 2 || res.ShellRan[0].Command != "touch granted-c" || res.ShellRan[1].Command != "echo SHELL-OUT-c" || !made("granted-c") || made("stamp-evil") {
		t.Fatalf("shell_ran = %+v (granted-c %v, evil %v)", res.ShellRan, made("granted-c"), made("stamp-evil"))
	}
	ran := false
	for _, ev := range e.events(sid, "tool.execution.completed") {
		if ev["tool"] == "Bash" && ev["resource"] == "touch granted-c" {
			ran = true
		}
	}
	if !ran {
		t.Fatal("the shell expansion left no tool.execution.completed event")
	}

	// A failing command: Claude Code's text, the output after "[stderr]".
	_, err = e.c.CommandsRenderWith(ctx, sid, "failing", "", client.RenderOptions{RunShell: true})
	if want := "Shell command failed for pattern \"!`sh -c 'echo out; echo err >&2; exit 3'`\": [stderr]\nout\nerr"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("failing render: %v\nwant suffix %q", err, want)
	}
	_, err = e.c.CommandsRenderWith(ctx, sid, "silent", "", client.RenderOptions{RunShell: true})
	if want := "Shell command failed for pattern \"!`sh -c 'exit 1'`\": "; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("silent render: %v\nwant suffix %q", err, want)
	}

	// The model loads the skill: the same rules, inside the turn, and
	// still no prompt.
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "m", Match: "^stamp d$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "stamp", "d")}},
			{Text: []string{"done"}},
		}},
		{Name: "g", Match: "^granted e$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s2", "granted", "e")}},
			{Text: []string{"done"}},
		}},
	}})
	submit := func(input string) *client.Turn {
		tr, err := e.c.TurnSubmitWith(ctx, sid, input, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return e.waitTurn(sid, tr.ID)
	}
	if tr := submit("stamp d"); tr.Status != "COMPLETED" || made("stamp-d") {
		t.Fatalf("unallowed turn = %+v (ran %v)", tr, made("stamp-d"))
	}
	reqs := e.d.Fake().RequestsFor("m")
	if txt := reqText(reqs[len(reqs)-1]); !strings.Contains(txt, "Shell command permission check failed for pattern ") || !strings.Contains(txt, "!`touch stamp-d \\u0026\\u0026 echo SHELL-OUT-d`") || strings.Contains(txt, "Result: SHELL-OUT-d") {
		t.Fatalf("unallowed skill result: %.400s", txt)
	}
	if tr := submit("granted e"); tr.Status != "COMPLETED" || !made("granted-e") {
		t.Fatalf("granted turn = %+v (ran %v)", tr, made("granted-e"))
	}
	reqs = e.d.Fake().RequestsFor("g")
	if txt := reqText(reqs[len(reqs)-1]); !strings.Contains(txt, "Result: SHELL-OUT-e") {
		t.Fatalf("granted skill result: %.300s", txt)
	}
}

// TestSkillFork: a "context: fork" skill loaded by the model runs in a
// subagent of the named type, and the skill tool returns the subagent's
// result instead of the instructions. Run by the user (skills.run) it
// starts a background subagent whose result is delivered to the session
// (EXT-04).
func TestSkillFork(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/research/SKILL.md": "---\ndescription: Research a topic.\ncontext: fork\nagent: general-purpose\n---\nFORK-BODY about $ARGUMENTS\n",
		"~/skills/inline/SKILL.md":   "---\ndescription: Inline.\n---\nINLINE-BODY\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if s := skillMap(t, e, sid)["research"]; s.Context != "fork" || s.Agent != "general-purpose" {
		t.Fatalf("skills.list research = %+v", s)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^look into tea$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "research", "tea")}},
			{Text: []string{"parent done"}},
		}},
		{Name: "child", Match: "FORK-BODY about", Steps: []fake.ScriptStep{{Text: []string{"FORK-RESULT-42"}}}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	if tr := e.run(e.c, sid, "look into tea"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	started := e.events(sid, "subagent.started")
	if len(started) != 1 || started[0]["subagent_type"] != "general-purpose" || started[0]["background"] != true || started[0]["call_id"] != "s1" {
		t.Fatalf("subagent.started = %v", started)
	}
	waitFor(t, "the skill's result", func() bool {
		reqs := e.d.Fake().Requests()
		return strings.Contains(reqText(reqs[len(reqs)-1]), "FORK-RESULT-42")
	})
	child := e.d.Fake().RequestsFor("child")
	if len(child) != 1 || !strings.Contains(reqText(child[0]), "FORK-BODY about tea") || !strings.Contains(reqText(child[0]), "Base directory for this skill:") {
		t.Fatalf("child requests = %d", len(child))
	}
	parent := e.d.Fake().RequestsFor("parent")
	if txt := reqText(parent[len(parent)-1]); !strings.Contains(txt, "Running in the background as @research") || strings.Contains(txt, "FORK-BODY") {
		t.Fatalf("the parent got the instructions instead of the result: %s", txt)
	}
	loaded := e.events(sid, "skill.loaded")
	if len(loaded) != 1 || loaded[0]["context"] != "fork" || loaded[0]["child_session_id"] != started[0]["child_session_id"] {
		t.Fatalf("skill.loaded = %v", loaded)
	}

	// User invocation: commands.render points at skills.run.
	r, err := e.c.CommandsRenderWith(ctx, sid, "research", "coffee", client.RenderOptions{RunShell: true})
	if err != nil || !r.Fork || r.Prompt != "" || r.Agent != "general-purpose" {
		t.Fatalf("render research = %+v, %v", r, err)
	}
	run, err := e.c.SkillsRun(ctx, sid, "/research", "coffee")
	if err != nil {
		t.Fatal(err)
	}
	if run.ChildSessionID == "" || run.ChildTurnID == "" || run.Name != "research-2" {
		t.Fatalf("skills.run = %+v", run)
	}
	// The subagent is named after the skill, as in Claude Code ("Running
	// in the background as @research"), the second one -2.
	if cs, err := e.c.SessionGet(ctx, run.ChildSessionID); err != nil || cs.Name != "research-2" {
		t.Fatalf("child session = %+v, %v", cs, err)
	}
	waitFor(t, "the forked skill's completion", func() bool {
		for _, ev := range e.events(sid, "subagent.completed") {
			if ev["child_session_id"] == run.ChildSessionID && ev["status"] == "completed" && ev["background"] == true {
				return true
			}
		}
		return false
	})
	// The result reaches the session as a completion notice.
	waitFor(t, "the completion notice in the session", func() bool {
		for _, rq := range e.d.Fake().RequestsFor("rest") {
			if txt := reqText(rq); strings.Contains(txt, "FORK-RESULT-42") && strings.Contains(txt, run.ChildSessionID) {
				return true
			}
		}
		return false
	})
	if n := len(e.d.Fake().RequestsFor("child")); n != 2 {
		t.Fatalf("child requests = %d", n)
	}

	if _, err := e.c.SkillsRun(ctx, sid, "inline", ""); rpcCode(err) != -32602 {
		t.Fatalf("skills.run of an inline skill: %v", err)
	}
	if _, err := e.c.SkillsRun(ctx, sid, "nope", ""); rpcCode(err) != -32001 {
		t.Fatalf("skills.run of an unknown skill: %v", err)
	}
	obs := e.d.Client(t)
	if _, err := obs.SessionAttach(ctx, sid, "observer"); err != nil {
		t.Fatal(err)
	}
	if _, err := obs.SkillsRun(ctx, sid, "research", ""); rpcCode(err) != -32004 {
		t.Fatalf("skills.run as observer: %v", err)
	}
}

// PROMPT: the Skill tool answers as Claude Code 2.1.337 does: "Launching
// skill: <name>", the skill's content after it in the same message, and
// on a second identical call a line saying it is already loaded.
func TestSkillToolResultAsClaudeCode(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/greet/SKILL.md": "---\ndescription: Greets.\n---\nGREET-BODY\n",
	}, nil)
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "one", Match: "^greet one$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("g1", "greet", "")}},
			{Text: []string{"hi"}},
		}},
		{Name: "two", Match: "^greet two$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("g2", "greet", "")}},
			{Text: []string{"hi again"}},
		}},
	}})
	for _, p := range []string{"greet one", "greet two"} {
		if tr := e.run(e.c, sid, p); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", tr)
		}
	}
	lastTool := func(rule string) providers.Message {
		reqs := e.d.Fake().RequestsFor(rule)
		msgs := reqs[len(reqs)-1].Messages
		return msgs[len(msgs)-1]
	}
	m := lastTool("one")
	if len(m.Blocks) != 2 || m.Blocks[0].(providers.ToolResultBlock).Content != "Launching skill: greet" ||
		!strings.HasPrefix(m.Blocks[1].(providers.TextBlock).Text, "Base directory for this skill: ") ||
		!strings.Contains(m.Blocks[1].(providers.TextBlock).Text, "\n\nGREET-BODY") {
		t.Fatalf("first call: %+v", m.Blocks)
	}
	m = lastTool("two")
	if len(m.Blocks) != 2 || m.Blocks[1].(providers.TextBlock).Text != "Skill /greet is already loaded above; instructions unchanged." {
		t.Fatalf("second call: %+v", m.Blocks)
	}
}

// PROMPT: after a compaction the skills loaded before it come back as
// Claude Code's invoked_skills reminder.
func TestInvokedSkillsAfterCompaction(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/greet/SKILL.md": "---\ndescription: Greets.\n---\nGREET-BODY\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "one", Match: "^greet one$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("g1", "greet", "")}},
			{Text: []string{"hi"}},
		}},
		{Name: "sum", Match: "CRITICAL: Respond with TEXT ONLY", Steps: []fake.ScriptStep{{Text: []string{"<summary>greeted</summary>"}}}},
		{Name: "after", Match: "^after$", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}},
	}})
	if tr := e.run(e.c, sid, "greet one"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	ct, err := e.c.SessionCompact(ctx, sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the compaction", func() bool {
		tr, err := e.c.TurnGet(ctx, sid, ct.ID)
		return err == nil && tr.Status == "COMPLETED"
	})
	if tr := e.run(e.c, sid, "after"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("after")
	got := modelContext(reqs[0])
	if !strings.Contains(got, "The following skills were invoked EARLIER in this session") ||
		!strings.Contains(got, "### Skill: greet\nPath: userSettings:greet\n\nBase directory for this skill: ") {
		t.Fatalf("no invoked skills reminder:\n%s", got)
	}
}

// D345-20 (Claude Code 2.1.345): a skill saved a moment ago in an
// existing skills folder is never "unknown". The Skill tool re-reads the
// folders on a miss instead of trusting the snapshot of the last
// seconds.
func TestSkillSavedJustNowIsKnown(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/greet/SKILL.md": "---\ndescription: Greets.\n---\nGREET-BODY\n",
	}, nil)
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "one", Match: "^greet one$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("g1", "greet", "")}},
			{Text: []string{"hi"}},
		}},
		{Name: "two", Match: "^fresh$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("g2", "fresh", "")}},
			{Text: []string{"done"}},
		}},
	}})
	if tr := e.run(e.c, sid, "greet one"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	// The snapshot is warm; the new skill lands inside its lifetime.
	e.write("~/skills/fresh/SKILL.md", "---\ndescription: Fresh.\n---\nFRESH-BODY\n")
	if tr := e.run(e.c, sid, "fresh"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("two")
	msgs := reqs[len(reqs)-1].Messages
	// The message of the Skill result: a skill listing that names the
	// new skill may follow it in the same request.
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if len(m.Blocks) == 0 {
			continue
		}
		if tr, ok := m.Blocks[0].(providers.ToolResultBlock); ok {
			var body providers.TextBlock
			if len(m.Blocks) > 1 {
				body, _ = m.Blocks[1].(providers.TextBlock)
			}
			if tr.Content != "Launching skill: fresh" || !strings.Contains(body.Text, "FRESH-BODY") {
				t.Fatalf("a skill saved just now was not loaded: %+v", m.Blocks)
			}
			return
		}
	}
	t.Fatalf("no Skill result in the request: %+v", msgs)
}

// D346-19 (Claude Code 2.1.346, live probe captures/cc-2.1.346/
// skill-fork): a "context: fork" skill answers `Skill "<name>" completed
// (forked execution).`, a blank line, `Result:` and the report; a skill
// whose agent is not loaded runs on general-purpose and the report
// opens with a NOTE saying so.
func TestSkillForkResultAndMissingAgent(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/research/SKILL.md": "---\ndescription: Research a topic.\ncontext: fork\nagent: general-purpose\n---\nFORK-BODY about $ARGUMENTS\n",
		"~/skills/lost/SKILL.md":     "---\ndescription: Names an agent nobody has.\ncontext: fork\nagent: nosuchagent\n---\nLOST-BODY\n",
		"~/skills/tail/SKILL.md":     "---\ndescription: Ends on a tool call.\ncontext: fork\nagent: general-purpose\n---\nTAIL-BODY\n",
	}, nil)
	sid := e.headless(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "pa", Match: "^look into tea$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "research", "tea")}},
			{Text: []string{"parent done"}},
		}},
		{Name: "pb", Match: "^use lost$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s2", "lost", "")}},
			{Text: []string{"parent done"}},
		}},
		{Name: "ca", Match: "FORK-BODY about", Steps: []fake.ScriptStep{{Text: []string{"FORK-RESULT-42"}}}},
		{Name: "cb", Match: "LOST-BODY", Steps: []fake.ScriptStep{{Text: []string{"LOST-RESULT-7"}}}},
		{Name: "pt", Match: "^use tail$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s3", "tail", "")}},
			{Text: []string{"parent done"}},
		}},
		// The fork's last response has no text: its result is the run's
		// last text, not "Command completed" (Claude Code 2.1.349,
		// D349-22).
		{Name: "ct", Match: "TAIL-BODY", Steps: []fake.ScriptStep{
			{Text: []string{"TAIL-TEXT-9"}, ToolCalls: []fake.ToolCall{{ID: "g1", Name: "Glob", Args: json.RawMessage(`{"pattern":"*.none"}`)}}},
			{},
		}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	result := func(rule, prompt string) string {
		t.Helper()
		if tr := e.run(e.c, sid, prompt); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", tr)
		}
		reqs := e.d.Fake().RequestsFor(rule)
		msgs := reqs[len(reqs)-1].Messages
		for _, b := range msgs[len(msgs)-1].Blocks {
			if tr, ok := b.(providers.ToolResultBlock); ok {
				if tr.IsError {
					t.Fatalf("%s: error result %q", rule, tr.Content)
				}
				return tr.Content
			}
		}
		t.Fatalf("%s: no tool result", rule)
		return ""
	}
	if got, want := result("pa", "look into tea"), "Skill \"research\" completed (forked execution).\n\nResult:\nFORK-RESULT-42"; got != want {
		t.Fatalf("forked result = %q, want %q", got, want)
	}
	if got, want := result("pt", "use tail"), "Skill \"tail\" completed (forked execution).\n\nResult:\nTAIL-TEXT-9"; got != want {
		t.Fatalf("forked result ending on a tool call = %q, want %q", got, want)
	}
	want := "Skill \"lost\" completed (forked execution).\n\nResult:\nNOTE: the agent 'nosuchagent' that this skill names is not loaded. The skill uses 'general-purpose' instead, with that agent's tools and instructions.\nLOST-RESULT-7"
	if got := result("pb", "use lost"); got != want {
		t.Fatalf("missing-agent result = %q, want %q", got, want)
	}
	// In a terminal session it runs in the background, under the skill's
	// name (2.1.354, live, captures cc-2.1.354/told/forwarded-words).
	inTerminal := e.session(e.c, "admin")
	if tr := e.run(e.c, inTerminal, "use lost"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	want = "Skill \"lost\" launched (forked execution, running in the background).\n\nNOTE: the agent 'nosuchagent' that this skill names is not loaded. The skill uses 'general-purpose' instead, with that agent's tools and instructions.\nRunning in the background as @lost"
	// In any request and message: a fork that ends before the next
	// request has its notice after the result, and the notice is then
	// the text the script's rules match.
	if !slices.ContainsFunc(e.d.Fake().Requests(), func(r providers.Request) bool {
		return slices.ContainsFunc(r.Messages, func(m providers.Message) bool {
			return slices.ContainsFunc(m.Blocks, func(b providers.ContentBlock) bool {
				tr, ok := b.(providers.ToolResultBlock)
				return ok && tr.Content == want
			})
		})
	}) {
		t.Fatalf("no result %q", want)
	}
	var types []any
	for _, ev := range e.events(sid, "subagent.started") {
		types = append(types, ev["subagent_type"])
	}
	if len(types) != 3 || types[2] != "general-purpose" {
		t.Fatalf("subagent types = %v", types)
	}
}

// A skill the user starts in a subagent begins no turn, yet the session
// is titled from its line and the "/" menu's description of it (2.1.354,
// live, captures cc-2.1.354/told/forwarded-words).
func TestTypedForkTitlesTheSession(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/research/SKILL.md": "---\ndescription: Research a topic.\ncontext: fork\n---\nFORK-BODY about $ARGUMENTS\n",
	}, func(c *config.Config) { on := true; c.Agents.AutoName = &on })
	for name, want := range map[string]string{
		"research":    "<session>\n/research green tea Research a topic.\n</session>",
		"code-review": "<session>\n/code-review green tea Review the current diff or a PR for bugs\n</session>",
	} {
		sid := e.session(e.c, "admin")
		if _, err := e.c.SkillsRun(context.Background(), sid, name, "green tea"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the title request of /"+name, func() bool {
			return slices.ContainsFunc(e.d.Fake().Requests(), func(r providers.Request) bool {
				return strings.Contains(r.Messages[len(r.Messages)-1].Text(), want)
			})
		})
	}
}
