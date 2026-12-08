package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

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
		cr.ArgumentHint != "[low|medium|high|xhigh|max] [--fix] [--comment] [<pr#>|<branch>|<path>] [--max-findings <n>|all]" {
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
	// foreground, whose subagent has no ReportFindings.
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
	if err != nil || run.Name != "code-review" || run.ChildSessionID == "" {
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
	if err != nil || run2.Name != "code-review-2" {
		t.Fatalf("second skills.run = %+v, %v", run2, err)
	}
	if cs, err := e.c.SessionGet(ctx, run2.ChildSessionID); err != nil || cs.Name != "code-review-2" {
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
	if l == nil {
		return nil
	}
	var out []client.CommandInfo
	for _, c := range l.Commands {
		if c.Source != "bundled" {
			out = append(out, c)
		}
	}
	return out
}
