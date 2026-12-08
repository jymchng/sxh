package extmodule_test

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/providers"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

func skillCall(id, name, arguments string) fake.ToolCall {
	args, _ := json.Marshal(map[string]any{"name": name, "arguments": arguments})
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
// in the Skills list, not loadable) until a file matching one of its
// globs was read in the session; the user can run it as /name at any
// time. Skills of .claude/skills are discovered like .sxh/skills
// (EXT-04).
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
	if txt := reqText(reqs[1]); !strings.Contains(txt, `unknown skill \"gostyle\"`) || strings.Contains(txt, "GOSTYLE-BODY") {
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

	// The user can always run a skill with paths.
	r, err := e.c.CommandsRender(ctx, sid, "docs", "")
	if err != nil || !strings.Contains(r.Prompt, "DOCS-BODY") {
		t.Fatalf("render docs = %+v, %v", r, err)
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

// TestSkillShellUnderPermissions: the !`cmd` expansions of a skill run
// as Bash calls of the session. In the default mode a command
// needs an approval: denied, the command does not run and the skill
// fails; approved, its output replaces the expansion. Without run_shell
// commands.render leaves the expansion as text. Argument text cannot
// add an expansion (EXT-04).
func TestSkillShellUnderPermissions(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/stamp/SKILL.md": "---\ndescription: Stamp.\n---\nResult: !`touch stamp-$0 && echo SHELL-OUT-$0`\nNote: $1\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	stamp := func(n string) bool {
		_, err := os.Stat(filepath.Join(e.ws, "stamp-"+n))
		return err == nil
	}

	// Plain render: nothing runs.
	r, err := e.c.CommandsRender(ctx, sid, "stamp", "a")
	if err != nil || !r.ShellExpansion || !strings.Contains(r.Prompt, "!`touch stamp-a && echo SHELL-OUT-a`") || len(r.ShellRan) != 0 || stamp("a") {
		t.Fatalf("plain render = %+v, %v", r, err)
	}

	type result struct {
		r   *client.RenderedCommand
		err error
	}
	render := func(args string) chan result {
		ch := make(chan result, 1)
		go func() {
			r, err := e.c.CommandsRenderWith(ctx, sid, "stamp", args, client.RenderOptions{RunShell: true})
			ch <- result{r, err}
		}()
		return ch
	}

	// Denied: the command does not run and the render fails.
	ch := render("b")
	ap := pendingApproval(t, e, sid)
	if ap.Tool != "Bash" || ap.Resource != "touch stamp-b && echo SHELL-OUT-b" || ap.RequestedBy != "skill:stamp" {
		t.Fatalf("approval = %+v", ap)
	}
	if _, err := e.c.PermissionDeny(ctx, ap.ID, "no"); err != nil {
		t.Fatal(err)
	}
	if res := <-ch; rpcCode(res.err) != -32002 || !strings.Contains(res.err.Error(), "denied") || stamp("b") {
		t.Fatalf("denied render = %+v, %v (ran: %v)", res.r, res.err, stamp("b"))
	}

	// Approved: the output replaces the expansion. The second argument
	// carries an expansion of its own, which stays text.
	ch = render("c '!`touch stamp-evil`'")
	ap = pendingApproval(t, e, sid)
	if _, err := e.c.PermissionApprove(ctx, ap.ID, client.ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	res := <-ch
	if res.err != nil {
		t.Fatal(res.err)
	}
	if p := res.r.Prompt; !strings.Contains(p, "Result: SHELL-OUT-c\n") || !strings.Contains(p, "Note: !`touch stamp-evil`") || strings.Contains(p, "touch stamp-c") {
		t.Fatalf("approved render prompt:\n%s", p)
	}
	if len(res.r.ShellRan) != 1 || res.r.ShellRan[0].Command != "touch stamp-c && echo SHELL-OUT-c" || !stamp("c") || stamp("evil") {
		t.Fatalf("shell_ran = %+v (stamp c %v, evil %v)", res.r.ShellRan, stamp("c"), stamp("evil"))
	}
	ran := false
	for _, ev := range e.events(sid, "tool.execution.completed") {
		if ev["tool"] == "Bash" && ev["resource"] == "touch stamp-c && echo SHELL-OUT-c" {
			ran = true
		}
	}
	if !ran {
		t.Fatal("the shell expansion left no tool.execution.completed event")
	}

	// The model loads the skill: same gate, inside the turn.
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "m", Match: "^stamp (d|e)$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "stamp", "d")}},
			{Text: []string{"done"}},
		}},
	}})
	submit := func(input string, approve bool) *client.Turn {
		tr, err := e.c.TurnSubmitWith(ctx, sid, input, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		ap := pendingApproval(t, e, sid)
		if ap.TurnID != tr.ID || ap.Tool != "Bash" {
			t.Fatalf("approval in the turn = %+v", ap)
		}
		if _, err := e.c.PermissionDecide(ctx, ap.ID, approve, ""); err != nil {
			t.Fatal(err)
		}
		return e.waitTurn(sid, tr.ID)
	}
	if tr := submit("stamp d", false); tr.Status != "COMPLETED" || stamp("d") {
		t.Fatalf("denied turn = %+v (ran %v)", tr, stamp("d"))
	}
	reqs := e.d.Fake().RequestsFor("m")
	if txt := reqText(reqs[len(reqs)-1]); !strings.Contains(txt, "skill stamp was not loaded") || !strings.Contains(txt, "denied") || strings.Contains(txt, "Result: SHELL-OUT-d") {
		t.Fatalf("denied skill result: %.300s", txt)
	}
	if tr := submit("stamp e", true); tr.Status != "COMPLETED" || !stamp("d") {
		t.Fatalf("approved turn = %+v (ran %v)", tr, stamp("d"))
	}
	reqs = e.d.Fake().RequestsFor("m")
	if txt := reqText(reqs[len(reqs)-1]); !strings.Contains(txt, "Result: SHELL-OUT-d") {
		t.Fatalf("approved skill result: %.300s", txt)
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
	if len(started) != 1 || started[0]["subagent_type"] != "general-purpose" || started[0]["background"] != false || started[0]["call_id"] != "s1" {
		t.Fatalf("subagent.started = %v", started)
	}
	child := e.d.Fake().RequestsFor("child")
	if len(child) != 1 || !strings.Contains(reqText(child[0]), "FORK-BODY about tea") || !strings.Contains(reqText(child[0]), "Base directory for this skill:") {
		t.Fatalf("child requests = %d", len(child))
	}
	parent := e.d.Fake().RequestsFor("parent")
	if txt := reqText(parent[len(parent)-1]); !strings.Contains(txt, "FORK-RESULT-42") || strings.Contains(txt, "FORK-BODY") {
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
	if run.ChildSessionID == "" || run.ChildTurnID == "" || run.Name != "research" {
		t.Fatalf("skills.run = %+v", run)
	}
	// The subagent is named after the skill, as in Claude Code ("Running
	// in the background as @research").
	if cs, err := e.c.SessionGet(ctx, run.ChildSessionID); err != nil || cs.Name != "research" {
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
