package extmodule_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// TestBundledSkills: the skills that ship with sxh (Claude Code 2.1.337's
// bundled skills) are in commands.list with scope bundled, their menu
// text and aliases; skills.list gives the model's description; the
// model's listing has those it may invoke, in Claude Code's order after
// the user's skills; a bundled skill shadows a user skill of its name;
// aliases render; /doctor carries its notice; /debug turns the session's
// debug log on.
func TestBundledSkills(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/mine/SKILL.md":     "---\ndescription: Mine.\n---\nMINE\n",
		"~/skills/simplify/SKILL.md": "---\ndescription: My simplify.\n---\nMY-SIMPLIFY\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	cl, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	cmds := commandMap(cl)
	for _, name := range []string{"batch", "dataviz", "debug", "doctor", "fewer-permission-prompts", "loop", "run", "run-skill-generator", "simplify", "update-config", "verify"} {
		if c := cmds[name]; c.Kind != "skill" || c.Scope != "bundled" || c.Source != "bundled" || c.Path != "" {
			t.Errorf("%s = %+v", name, c)
		}
	}
	if c := cmds["loop"]; c.Description != "Repeat a prompt or command on an interval (e.g. /loop 5m /foo)" ||
		c.ArgumentHint != "[interval] [prompt]" || strings.Join(c.Aliases, ",") != "proactive" {
		t.Errorf("loop = %+v", c)
	}
	if c := cmds["doctor"]; strings.Join(c.Aliases, ",") != "checkup" || c.ArgumentHint != "[prompt-audit [<path>]]" {
		t.Errorf("doctor = %+v", c)
	}
	if !strings.Contains(mustJSON(cl.Problems), `skill \"simplify\" is shadowed by the bundled skill`) {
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
	if got := strings.Join(order, ","); !strings.Contains(got, "mine,dataviz,update-config,simplify,fewer-permission-prompts,loop,workflow-authoring,run") &&
		!strings.Contains(got, "mine,dataviz,update-config,simplify,fewer-permission-prompts,loop,run") {
		t.Errorf("listing order %s\n%s", got, sys)
	}
	for _, hidden := range []string{"- debug:", "- doctor:", "- batch:", "- verify:", "- run-skill-generator:", "MY-SIMPLIFY"} {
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
// skills but /doctor; the shadowed user skill comes back.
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
	if strings.Join(bundled, ",") != "doctor" {
		t.Fatalf("bundled with the kill switch: %v", bundled)
	}
	if c := commandMap(cl)["simplify"]; c.Scope != "user" {
		t.Fatalf("simplify = %+v", c)
	}
}
