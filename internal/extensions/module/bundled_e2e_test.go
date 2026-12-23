package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestBundledSkills: the skills that ship with sxh (Claude Code 2.1.337's
// bundled skills) are in commands.list with scope bundled, their menu
// text and aliases; skills.list gives the model's description; the
// model's listing has those it may invoke, in Claude Code's order after
// the user's skills; a user skill of a bundled skill's name wins and the
// bundled one is left out (Claude Code 2.1.337's order);
// aliases render; /doctor carries its notice; /debug turns the session's
// debug log on.
func TestBundledSkills(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/mine/SKILL.md":     "---\ndescription: Mine.\n---\nMINE\n",
		"~/skills/simplify/SKILL.md": "---\ndescription: My simplify.\n---\nMY-SIMPLIFY\n",
	}, allowSkills)
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	cl, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	cmds := commandMap(cl)
	for _, name := range []string{"batch", "dataviz", "debug", "doctor", "fewer-permission-prompts", "loop", "run", "run-skill-generator", "update-config", "verify"} {
		if c := cmds[name]; c.Kind != "skill" || c.Scope != "bundled" || c.Source != "bundled" || c.Path != "" {
			t.Errorf("%s = %+v", name, c)
		}
	}
	if c := cmds["loop"]; c.MenuDescription != "Repeat a prompt or command on an interval (e.g. /loop 5m /foo)" ||
		!strings.HasPrefix(c.Description, "Run a prompt or slash command on a recurring interval") ||
		c.ArgumentHint != "[interval] [prompt]" || strings.Join(c.Aliases, ",") != "proactive" {
		t.Errorf("loop = %+v", c)
	}
	// The workflow-authoring skill is listed as Claude Code 2.1.341's
	// "/" menu shows it: a bundled skill with its short menu line.
	if c := cmds["workflow-authoring"]; c.Scope != "bundled" || c.Source != "bundled" ||
		c.MenuDescription != "Load the reference for writing Workflow tool scripts" {
		t.Errorf("workflow-authoring = %+v", c)
	}
	if c := cmds["doctor"]; strings.Join(c.Aliases, ",") != "checkup" || c.ArgumentHint != "[prompt-audit [<path>]]" {
		t.Errorf("doctor = %+v", c)
	}
	if c := cmds["simplify"]; c.Kind != "skill" || c.Scope != "user" || c.Description != "My simplify." {
		t.Errorf("simplify = %+v (the user's skill wins over the bundled one)", c)
	}
	if strings.Contains(mustJSON(cl.Problems), "simplify") {
		t.Errorf("problems %s", mustJSON(cl.Problems))
	}
	sk := skillMap(t, e, sid)
	if s := sk["loop"]; !strings.HasPrefix(s.Description, "Run a prompt or slash command on a recurring interval") ||
		s.MenuDescription == "" || !s.ModelInvocable || s.EstimatedTokens == 0 {
		t.Errorf("skills.list loop = %+v", s)
	}
	if s := sk["debug"]; s.ModelInvocable || !s.UserInvocable {
		t.Errorf("skills.list debug = %+v", s)
	}
	// keybindings-help is Claude Code's userInvocable: false skill: the
	// model's, not a slash command.
	if s := sk["keybindings-help"]; !s.ModelInvocable || s.UserInvocable {
		t.Errorf("skills.list keybindings-help = %+v", s)
	}
	if _, ok := cmds["keybindings-help"]; ok {
		t.Error("keybindings-help is a slash command")
	}
	// /doctor prompt-audit hands off to claude-api.
	if r, err := e.c.CommandsRender(ctx, sid, "doctor", "prompt-audit src"); err != nil ||
		!strings.Contains(r.Prompt, "/claude-api\n\n# Building LLM-Powered Applications with Claude") || !strings.HasSuffix(r.Prompt, "## User Request\n\nprompt-audit src") {
		t.Errorf("doctor prompt-audit = %.300q %v", r.Prompt, err)
	}

	// /doctor carries the machine checks (Claude Code 2.1.352): the
	// session shell's start time, before the report format.
	if r, err := e.c.CommandsRender(ctx, sid, "doctor", ""); err != nil ||
		!regexp.MustCompile(`(?s)## Machine checks\n\n.*\n- Shell start, without startup files: \d+ ms \(fastest of 3 runs of /\S+ --version\).*## Report format\n`).MatchString(r.Prompt) ||
		!strings.Contains(r.Prompt, "Start this section with the machine checks.") {
		t.Errorf("doctor machine checks = %q %v", r.Prompt, err)
	}

	// Rendering, by alias too.
	r, err := e.c.CommandsRender(ctx, sid, "proactive", "5m /foo")
	if err != nil || r.Name != "loop" || !strings.HasPrefix(r.Prompt, "Skill: loop\n# /loop — schedule a recurring or self-paced prompt") ||
		!strings.Contains(r.Prompt, "5m /foo") {
		t.Fatalf("render proactive = %+v %v", r, err)
	}
	r, err = e.c.CommandsRender(ctx, sid, "checkup", "")
	if err != nil || r.Notice != "/status checks your setup if the model can't be reached" || !strings.Contains(r.Prompt, "# sxh Doctor") {
		t.Fatalf("render checkup = %+v %v", r, err)
	}
	r, err = e.c.CommandsRender(ctx, sid, "verify", "")
	if err != nil || !strings.Contains(r.Prompt, "Base directory for this skill: ") || !strings.Contains(r.Prompt, "/bundled-skills/") {
		t.Fatalf("render verify = %+v %v", r, err)
	}
	r, err = e.c.CommandsRender(ctx, sid, "debug", "it hangs")
	logPath := filepath.Join(e.user, "debug", sid+".txt")
	if err != nil || !strings.Contains(r.Prompt, "## Debug Logging Just Enabled") || !strings.Contains(r.Prompt, "`"+logPath+"`") ||
		!strings.Contains(r.Prompt, "## Issue Description\n\nit hangs\n") {
		t.Fatalf("render debug = %+v %v", r, err)
	}
	r, _ = e.c.CommandsRender(ctx, sid, "debug", "")
	if strings.Contains(r.Prompt, "Just Enabled") {
		t.Fatal("debug logging was not on the second time")
	}

	// The model's listing: the user's skills, then the bundled ones in
	// Claude Code's order; no skill with disable-model-invocation.
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "load", Match: "^load it$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("l1", "loop", "every 2 hours")}},
			{Text: []string{"ok"}},
		}},
	}})
	if tr := e.run(e.c, sid, "load it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("load")
	sys := modelContext(reqs[0])
	var order []string
	for _, line := range strings.Split(sys, "\n") {
		if name, _, ok := strings.Cut(strings.TrimPrefix(line, "- "), ":"); ok && strings.HasPrefix(line, "- ") && !strings.Contains(name, " ") {
			order = append(order, name)
		}
	}
	// Claude Code's registration order, /code-review included; its
	// built-in /security-review after the skills.
	if got := strings.Join(order, ","); !strings.HasSuffix(got, "mine,simplify,dataviz,update-config,keybindings-help,code-review,fewer-permission-prompts,loop,claude-api,workflow-authoring,run,plugin-authoring,init,security-review") &&
		!strings.HasSuffix(got, "mine,simplify,dataviz,update-config,keybindings-help,code-review,fewer-permission-prompts,loop,claude-api,run,plugin-authoring,init,security-review") {
		t.Errorf("listing order %s\n%s", got, sys)
	}
	for _, hidden := range []string{"- debug:", "- doctor:", "- batch:", "- verify:", "- run-skill-generator:", "MY-SIMPLIFY", "- simplify: Review the changed code"} {
		if strings.Contains(sys, hidden) {
			t.Errorf("listing has %q", hidden)
		}
	}
	msgs := reqs[len(reqs)-1].Messages
	m := msgs[len(msgs)-1]
	if len(m.Blocks) != 2 || m.Blocks[0].(providers.ToolResultBlock).Content != "Launching skill: loop" ||
		!strings.Contains(m.Blocks[1].(providers.TextBlock).Text, "just the interval `2h`") {
		t.Fatalf("Skill loop: %+v", m.Blocks)
	}
	if loaded := mustJSON(e.events(sid, "skill.loaded")); !strings.Contains(loaded, "bundled:loop") {
		t.Errorf("skill.loaded = %s", loaded)
	}
}

// TestBundledSkillsKillSwitch: disableBundledSkills removes the bundled
// skills but /doctor, and /security-review (a built-in command in Claude
// Code), which stays typable but hidden from the model; the shadowed
// user skill comes back.
func TestBundledSkillsKillSwitch(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/simplify/SKILL.md": "---\ndescription: My simplify.\n---\nMY-SIMPLIFY\n",
		"~/settings.json":            `{"disableBundledSkills": true}`,
	}, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.ws, ".sxh"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.write(".sxh/settings.json", `{"disableBundledSkills": true}`)
	sid := e.session(e.c, "admin")
	cl, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var bundled []string
	for _, c := range cl.Commands {
		if c.Scope == "bundled" {
			bundled = append(bundled, c.Name)
		}
	}
	if strings.Join(bundled, ",") != "doctor,security-review" {
		t.Fatalf("bundled with the kill switch: %v", bundled)
	}
	if c := commandMap(cl)["simplify"]; c.Scope != "user" {
		t.Fatalf("simplify = %+v", c)
	}
}

func hasTool(req providers.Request, name string) bool {
	for _, n := range toolNames(req) {
		if n == name {
			return true
		}
	}
	return false
}

// TOOL-100..TOOL-107: Claude Code 2.1.337's bundled /code-review (alias
// /review) and /simplify, and its ReportFindings tool: the "/" menu
// entries, the skill listing, the forked review the user starts, its
// notice when it reuses the level typed last, the subagent's name, the
// Skill tool's run, and the tool only in the main session.
func TestBundledCodeReview(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	// commands.list: the bundled skills with Claude Code's menu lines.
	l, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]client.CommandInfo{}
	for _, c := range l.Commands {
		byName[c.Name] = c
	}
	cr, sim := byName["code-review"], byName["simplify"]
	if cr.Kind != "skill" || cr.Source != "bundled" || strings.Join(cr.Aliases, ",") != "review" ||
		cr.MenuDescription != "Review the current diff or a PR for bugs" ||
		cr.ArgumentHint != "[low|medium|high|xhigh|max] [--fix] [--comment] [<pr#>|<branch>|<path>] [--include-nits] [--include-pre-existing] [--stack] [--max-findings <n>|all]" {
		t.Fatalf("code-review = %+v", cr)
	}
	if sim.MenuDescription != "Clean up the changed code without changing behavior" || sim.ArgumentHint != "[<target>]" {
		t.Fatalf("simplify = %+v", sim)
	}

	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^please review$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "code-review", "high")}},
			{Text: []string{"parent done"}},
		}},
		{Name: "review", Match: "effort", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"[]"}}}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})

	// The model loads it with the Skill tool: a forked review in the
	// background, whose subagent goes without ReportFindings (2.1.354,
	// live, captures cc-2.1.354/told/forwarded-words; under -p it runs
	// in the foreground and has it: print/skill-fork-tools.txt).
	if tr := e.run(e.c, sid, "please review"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	parent := e.d.Fake().RequestsFor("parent")
	first := reqText(parent[0])
	if !hasTool(parent[0], "ReportFindings") {
		t.Fatalf("main session tools = %v", toolNames(parent[0]))
	}
	listing := "- code-review: Review the current diff, or a PR number/branch/path target, for correctness bugs"
	if i, j := strings.Index(first, listing), strings.Index(first, "- simplify: Review the changed code for reuse"); i < 0 || j < i {
		t.Fatalf("skill listing lacks the bundled skills in order")
	}
	waitFor(t, "the review's request", func() bool { return len(e.d.Fake().RequestsFor("review")) > 0 })
	review := e.d.Fake().RequestsFor("review")
	if len(review) == 0 {
		t.Fatal("no review subagent request")
	}
	rt := reqText(review[0])
	if !strings.Contains(rt, "high effort \\u2192 4 inline angles (bugs + conventions)") && !strings.Contains(rt, "high effort → 4 inline angles (bugs + conventions)") {
		t.Fatalf("review prompt: %.400s", rt)
	}
	if hasTool(review[0], "ReportFindings") {
		t.Fatalf("subagent tools = %v", toolNames(review[0]))
	}

	// The user types /review low: commands.render keeps the level and
	// sends the client to skills.run.
	r, err := e.c.CommandsRenderWith(ctx, sid, "review", "low", client.RenderOptions{RunShell: true, Invocation: true})
	if err != nil || !r.Fork || r.Prompt != "" || r.Name != "code-review" || r.Effort != "low" || r.Notice != "" {
		t.Fatalf("render /review low = %+v, %v", r, err)
	}
	run, err := e.c.SkillsRun(ctx, sid, "code-review", "low")
	if err != nil || run.Name != "code-review-2" || run.ChildSessionID == "" {
		t.Fatalf("skills.run = %+v, %v", run, err)
	}
	// No level typed: the last one is reused, and the user is told so.
	r, err = e.c.CommandsRenderWith(ctx, sid, "code-review", "--max-findings 2", client.RenderOptions{RunShell: true, Invocation: true})
	if err != nil || !r.Fork || r.Effort != "low" {
		t.Fatalf("render /code-review = %+v, %v", r, err)
	}
	if want := "Reusing low effort, the level you typed last time. Type a level like `/code-review high` to change it."; r.Notice != want {
		t.Fatalf("notice = %q", r.Notice)
	}
	r, err = e.c.CommandsRenderWith(ctx, sid, "code-review", "", client.RenderOptions{RunShell: true, Invocation: true})
	if want := "Reusing low effort, the level you typed last time. Type a level like `/code-review high` to change it. Reporting up to 2 findings, the limit you set last time with `--max-findings`. Pass `--max-findings default` to go back to the usual limit."; err != nil || r.Notice != want {
		t.Fatalf("notice = %q, %v", r.Notice, err)
	}
	run2, err := e.c.SkillsRun(ctx, sid, "code-review", "")
	if err != nil || run2.Name != "code-review-3" {
		t.Fatalf("second skills.run = %+v, %v", run2, err)
	}
	if cs, err := e.c.SessionGet(ctx, run2.ChildSessionID); err != nil || cs.Name != "code-review-3" {
		t.Fatalf("child = %+v, %v", cs, err)
	}
	waitFor(t, "the second review's prompt", func() bool {
		for _, rq := range e.d.Fake().RequestsFor("review") {
			txt := reqText(rq)
			if strings.Contains(txt, "Reporting up to 2 findings, the limit the user set last time") {
				return true
			}
		}
		return false
	})

	// /simplify runs inline.
	r, err = e.c.CommandsRenderWith(ctx, sid, "simplify", "src/", client.RenderOptions{RunShell: true, Invocation: true})
	if err != nil || r.Fork || !strings.HasPrefix(r.Prompt, "Review target: `src/`\n\n`/simplify → 4 cleanup agents in parallel → apply the fixes`") {
		t.Fatalf("render /simplify = %+v, %v", r, err)
	}
}

// S346-24 (Claude Code 2.1.346, live): a target that is not a pull
// request is read in place through git, and the paths of the Read deny
// rules in effect are named; --fix reviews the checkout as before.
func TestBundledCodeReviewTargetInPlace(t *testing.T) {
	t.Setenv("SXH_REPORT_FINDINGS", "1")
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.ws, ".sxh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, ".sxh", "settings.json"),
		[]byte(`{"permissions":{"deny":["Read(./secrets/**)","Bash(curl:*)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	r, err := e.c.CommandsRenderWith(ctx, sid, "code-review", "medium feature-x", client.RenderOptions{RunShell: true, Invocation: true})
	if err != nil {
		t.Fatal(err)
	}
	want := "Review target: `feature-x`\n\nIf that target is a branch, tag, commit or range that is not checked out here, read it in place through git, from this directory, and leave this checkout as it is:\n"
	note := "they see none of this.\n\nRead deny rules cover these paths, so do not read them through git either, and tell any subagent the same: \"./secrets/**\"\n\n"
	if !strings.HasPrefix(r.Prompt, want) || !strings.Contains(r.Prompt, note) {
		t.Fatalf("prompt: %s", r.Prompt)
	}
	for _, args := range []string{"medium --fix feature-x", "medium 12", "medium"} {
		r, err := e.c.CommandsRenderWith(ctx, sid, "code-review", args, client.RenderOptions{RunShell: true, Invocation: true})
		if err != nil || strings.Contains(r.Prompt, "read it in place through git") || strings.Contains(r.Prompt, "Read deny rules cover") {
			t.Fatalf("%q: %v\n%s", args, err, r.Prompt)
		}
	}
}

// TOOL-101: with SXH_REPORT_FINDINGS the review runs in the conversation
// and reports with the ReportFindings call; the command turn keeps the
// notice under the command line.
func TestBundledCodeReviewReportFindings(t *testing.T) {
	t.Setenv("SXH_REPORT_FINDINGS", "1")
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
	r, err := e.c.CommandsRenderWith(ctx, sid, "code-review", "medium", client.RenderOptions{RunShell: true, Invocation: true})
	if err != nil || r.Fork || r.Effort != "medium" {
		t.Fatalf("render = %+v, %v", r, err)
	}
	if !strings.Contains(r.Prompt, "Call the ReportFindings tool once to report this review's results") ||
		!strings.Contains(r.Prompt, "In every ReportFindings call for this review, set `level` to `medium`.") {
		t.Fatalf("prompt: %s", r.Prompt)
	}
	r2, err := e.c.CommandsRenderWith(ctx, sid, "code-review", "", client.RenderOptions{RunShell: true, Invocation: true})
	if err != nil || r2.Notice == "" {
		t.Fatalf("render = %+v, %v", r2, err)
	}
	tr, err := e.c.TurnSubmitWith(ctx, sid, "/code-review", client.SubmitOptions{Command: &client.SubmitCommand{Name: "code-review", Prompt: r2.Prompt, Notice: r2.Notice}})
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(sid, tr.ID)
	items, err := e.c.ConversationHistory(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		var c struct {
			Notice string `json:"notice"`
		}
		if it.Type == "user_message" && json.Unmarshal(it.Content, &c) == nil && c.Notice == r2.Notice {
			found = true
		}
	}
	if !found {
		t.Fatal("the command line has no notice")
	}
	reqs := e.d.Fake().Requests()
	if txt := reqText(reqs[len(reqs)-1]); strings.Contains(txt, "Reusing medium effort") {
		t.Fatal("the notice reached the model")
	}
}

// own is a command list without the bundled skills, which every session
// lists.
func own(l *client.CommandList) []client.CommandInfo {
	o, _ := ownCommands(l, nil)
	if o == nil {
		return nil
	}
	return o.Commands
}

// TOOL-111: /security-review is Claude Code 2.1.337's built-in prompt
// command: listed in the "/" menu and to the model with its description,
// run in the conversation, its git commands run before the prompt is
// sent, the reply rule at the end; outside a repository the model is told
// what to tell the user.
func TestBundledSecurityReview(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{"app.py": "print('hi')\n"}, allowSkills)
	ctx := context.Background()
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	sid := e.session(e.c, "admin")

	// Not a repository yet.
	r, err := e.c.CommandsRenderWith(ctx, sid, "security-review", "", client.RenderOptions{RunShell: true, Invocation: true})
	if err != nil || r.Fork || !strings.HasPrefix(r.Prompt, "Tell the user: /security-review needs to run inside a git repository, but the current working directory (`") {
		t.Fatalf("render outside a repository = %+v, %v", r, err)
	}

	remote := filepath.Join(t.TempDir(), "remote.git")
	git(e.ws, "init", "-q", "-b", "main")
	git(e.ws, "add", ".")
	git(e.ws, "commit", "-q", "-m", "first")
	git(e.ws, "init", "-q", "--bare", remote)
	git(e.ws, "remote", "add", "origin", remote)
	git(e.ws, "push", "-q", "origin", "main")
	git(e.ws, "remote", "set-head", "origin", "main")
	e.write("app.py", "import os\nos.system(input())\n")
	git(e.ws, "commit", "-q", "-am", "SECURITY-COMMIT run input")

	l, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var info client.CommandInfo
	for _, c := range l.Commands {
		if c.Name == "security-review" {
			info = c
		}
	}
	if info.Description != "Complete a security review of the pending changes on the current branch" || info.Source != "bundled" || info.ArgumentHint != "" {
		t.Fatalf("security-review = %+v", info)
	}

	r, err = e.c.CommandsRenderWith(ctx, sid, "security-review", "", client.RenderOptions{RunShell: true, Invocation: true})
	if err != nil || r.Fork || r.Name != "security-review" {
		t.Fatalf("render = %+v, %v", r, err)
	}
	for _, want := range []string{
		"\nYou are a senior security engineer conducting a focused security review of the changes on this branch.\n\nGIT STATUS:\n\n```\nOn branch main",
		"FILES MODIFIED:\n\n```\napp.py\n```",
		"SECURITY-COMMIT run input",
		"+os.system(input())",
		"3. Filter out any vulnerabilities where the sub-task reported a confidence less than 8.\n\nYour final reply must contain the markdown report and nothing else.",
	} {
		if !strings.Contains(r.Prompt, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, r.Prompt)
		}
	}
	if strings.Contains(r.Prompt, "!`git") || !strings.HasSuffix(r.Prompt, "and nothing else.") {
		t.Fatalf("prompt:\n%s", r.Prompt)
	}

	// The model may run it with the Skill tool: the prompt follows.
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^check security$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "security-review", "")}},
			{Text: []string{"report"}},
		}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}},
	}})
	if tr := e.run(e.c, sid, "check security"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("parent")
	if !strings.Contains(reqText(reqs[0]), "- security-review: Complete a security review of the pending changes on the current branch") {
		t.Fatal("security-review is not listed to the model")
	}
	if last := reqText(reqs[len(reqs)-1]); !strings.Contains(last, "+os.system(input())") || !strings.Contains(last, "Your final reply must contain the markdown report and nothing else.") {
		t.Fatalf("the Skill tool did not bring the prompt:\n%.3000s", last)
	}
}

// SXH_DISABLE_BUNDLED_SKILLS (CLAUDE_CODE_DISABLE_BUNDLED_SKILLS) removes
// every bundled skill, /code-review and /simplify too; /security-review,
// a built-in command in Claude Code, stays typable.
func TestBundledSkillsDisabled(t *testing.T) {
	t.Setenv("SXH_DISABLE_BUNDLED_SKILLS", "1")
	e := fullEnv(t, nil, nil)
	sid := e.session(e.c, "admin")
	l, err := e.c.CommandsList(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}
	sec := false
	for _, c := range l.Commands {
		if c.Name == "code-review" || c.Name == "simplify" {
			t.Fatalf("%s listed with bundled skills disabled", c.Name)
		}
		sec = sec || c.Name == "security-review"
	}
	if !sec {
		t.Fatal("/security-review is not typable")
	}
}

// Review C item 17: DISABLE_DOCTOR_COMMAND (the settings' env) leaves
// /doctor out of the commands, as Claude Code 2.1.339 answers `Unknown
// command: /doctor`.
func TestDoctorCommandSwitch(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/settings.json": `{"env": {"DISABLE_DOCTOR_COMMAND": "1"}}`,
	}, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.ws, ".sxh"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.write(".sxh/settings.json", `{"env": {"DISABLE_DOCTOR_COMMAND": "1"}}`)
	sid := e.session(e.c, "admin")
	cl, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	m := commandMap(cl)
	if _, ok := m["doctor"]; ok {
		t.Fatal("/doctor is listed under DISABLE_DOCTOR_COMMAND")
	}
	if _, ok := m["simplify"]; !ok {
		t.Fatal("the other bundled skills went too")
	}
}

// CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL (the settings' env) leaves
// claude-api out, as Claude Code 2.1.339 registers none; /doctor
// prompt-audit then says the skill is unavailable.
func TestClaudeAPISkillSwitch(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.ws, ".sxh"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.write(".sxh/settings.json", `{"env": {"CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL": "1"}}`)
	sid := e.session(e.c, "admin")
	cl, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	m := commandMap(cl)
	if _, ok := m["claude-api"]; ok {
		t.Fatal("/claude-api is listed under CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL")
	}
	if _, ok := m["plugin-authoring"]; !ok {
		t.Fatal("the other bundled skills went too")
	}
	r, err := e.c.CommandsRender(ctx, sid, "doctor", "prompt-audit")
	if err != nil || !strings.HasPrefix(r.Prompt, "Skill: doctor\nI ran `/doctor prompt-audit`") {
		t.Fatalf("doctor prompt-audit = %.200q %v", r.Prompt, err)
	}
}
