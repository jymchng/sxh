package extmodule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Claude Code 2.1.358 (live, case sk8): skillOverrides applies to the
// commands of the user's and the project's command folders as to
// skills, and /skills and /plugin list them with the skills.
func TestSkillOverridesOnFolderCommands(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		".sxh/settings.json": mustJSON(map[string]any{
			"skillOverrides": map[string]string{"quiet": "name-only", "manual": "user-invocable-only", "gone": "off"},
		}),
		"~/commands/plain.md":     "---\ndescription: PLAIN-DESC\n---\nPLAIN-BODY\n",
		"~/commands/quiet.md":     "---\ndescription: QUIET-DESC\n---\nQUIET-BODY\n",
		".sxh/commands/manual.md": "---\ndescription: MANUAL-DESC\n---\nMANUAL-BODY\n",
		".sxh/commands/gone.md":   "---\ndescription: GONE-DESC\n---\nGONE-BODY\n",
	}, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")

	l, err := e.c.SkillsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range l.Commands {
		got[c.Name] = c.Scope + "/" + c.Override
	}
	want := map[string]string{"plain": "user/", "quiet": "user/name-only", "manual": "project/user-invocable-only", "gone": "project/off"}
	if mustJSON(got) != mustJSON(want) {
		t.Fatalf("skills.list commands = %v, want %v", got, want)
	}
	for _, s := range l.Skills {
		if _, dup := want[s.Name]; dup {
			t.Fatalf("command %q is also among the skills", s.Name)
		}
	}

	cl, err := ownCommands(e.c.CommandsList(ctx, sid))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, c := range cl.Commands {
		names[c.Name] = true
	}
	if !names["plain"] || !names["quiet"] || !names["manual"] || names["gone"] {
		t.Fatalf("commands.list = %v", names)
	}
	if len(cl.Disabled) != 1 || cl.Disabled[0].Name != "gone" {
		t.Fatalf("commands.list disabled = %+v", cl.Disabled)
	}
	if _, err := e.c.CommandsRender(ctx, sid, "gone", ""); rpcCode(err) != -32001 {
		t.Fatalf("render of an off command: %v", err)
	}

	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "load", Match: "^load$", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{skillCall("s1", "manual", ""), skillCall("s2", "gone", ""), skillCall("s3", "quiet", ""), skillCall("s4", "plain", "")}},
		{Text: []string{"done"}},
	}}}})
	if tr := e.run(e.c, sid, "load"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("load")
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	sys := modelContext(reqs[0])
	for _, w := range []string{"- plain: PLAIN-DESC", "- quiet\n"} {
		if !strings.Contains(sys, w) {
			t.Fatalf("listing lacks %q:\n%s", w, sys)
		}
	}
	for _, not := range []string{"QUIET-DESC", "- manual", "- gone", "GONE-DESC"} {
		if strings.Contains(sys, not) {
			t.Fatalf("listing has %q:\n%s", not, sys)
		}
	}
	txt := reqText(reqs[1])
	for _, w := range []string{
		"Skill manual is disabled for model invocation in skillOverrides settings",
		"Skill gone is disabled for model invocation in skillOverrides settings",
		"QUIET-BODY", "PLAIN-BODY",
	} {
		if !strings.Contains(txt, w) {
			t.Fatalf("skill tool results lack %q: %s", w, txt)
		}
	}
	if strings.Contains(txt, "GONE-BODY") || strings.Contains(txt, "MANUAL-BODY") {
		t.Fatalf("a hidden command was loaded: %s", txt)
	}
}
