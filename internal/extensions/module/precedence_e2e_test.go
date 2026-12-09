package extmodule_test

import (
	"context"
	"strings"
	"testing"
)

// TestSkillPrecedenceCC: Claude Code 2.1.337's order of the command
// namespace, the first of a name answering: the user's skills, then the
// project's, then the legacy commands (user, then project), then the
// bundled skills. A user skill wins over a project skill, any skill over
// a command, and a user or project skill or command over a bundled skill.
func TestSkillPrecedenceCC(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, files: map[string]string{
		"~/skills/dup/SKILL.md":         "---\ndescription: user dup\n---\nUSER\n",
		".sxh/skills/dup/SKILL.md":      "---\ndescription: project dup\n---\nPROJECT\n",
		"~/commands/both.md":            "---\ndescription: user command\n---\nCMD\n",
		".sxh/skills/both/SKILL.md":     "---\ndescription: project skill\n---\nSKILL\n",
		"~/commands/cmd.md":             "---\ndescription: user cmd\n---\nU\n",
		".sxh/commands/cmd.md":          "---\ndescription: project cmd\n---\nP\n",
		".sxh/commands/loop.md":         "---\ndescription: my loop\n---\nMY LOOP\n",
		".sxh/skills/simplify/SKILL.md": "---\ndescription: my simplify\n---\nMY SIMPLIFY\n",
	}})
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	list, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	cmds := commandMap(list)
	for name, want := range map[string][3]string{
		"dup":      {"skill", "user", "user dup"},
		"both":     {"skill", "project", "project skill"},
		"cmd":      {"command", "user", "user cmd"},
		"loop":     {"command", "project", "my loop"},
		"simplify": {"skill", "project", "my simplify"},
	} {
		if c := cmds[name]; c.Kind != want[0] || c.Scope != want[1] || c.Description != want[2] {
			t.Errorf("%s = %+v, want %v", name, c, want)
		}
	}
	r, err := e.c.CommandsRender(ctx, sid, "loop", "")
	if err != nil || !strings.Contains(r.Prompt, "MY LOOP") {
		t.Fatalf("render loop = %+v %v", r, err)
	}
	r, err = e.c.CommandsRender(ctx, sid, "simplify", "")
	if err != nil || !strings.Contains(r.Prompt, "MY SIMPLIFY") {
		t.Fatalf("render simplify = %+v %v", r, err)
	}
}
