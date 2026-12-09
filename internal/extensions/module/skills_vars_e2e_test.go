package extmodule_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

// TestSkillVariables: a skill's "${CLAUDE_*}" variables, its named
// arguments and the "\$" escape are substituted as Claude Code 2.1.339
// does (EXT-04): the session id, the skill directory, the project
// directory; plugin variables stay as written outside a plugin. A
// command file gets the same, without a skill directory.
func TestSkillVariables(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, files: map[string]string{
		".claude/skills/vars/SKILL.md": "---\ndescription: Vars.\narguments: [who, what]\n---\nS=${CLAUDE_SESSION_ID} D=${CLAUDE_SKILL_DIR} P=${CLAUDE_PROJECT_DIR} R=${CLAUDE_PLUGIN_ROOT} W=$who X=$what E=\\$who\n",
		".claude/commands/cv.md":       "---\ndescription: Cv.\narguments: who\n---\nS=${CLAUDE_SESSION_ID} D=${CLAUDE_SKILL_DIR} P=${CLAUDE_PROJECT_DIR} W=$who\n",
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	r, err := e.c.CommandsRenderWith(ctx, sid, "vars", "ann", client.RenderOptions{Invocation: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.ws, ".claude", "skills", "vars")
	want := "S=" + sid + " D=" + dir + " P=" + e.ws + " R=${CLAUDE_PLUGIN_ROOT} W=ann X= E=$who\n"
	if !strings.HasSuffix(r.Prompt, "\n\n"+want) {
		t.Fatalf("skill prompt = %q, want suffix %q", r.Prompt, want)
	}
	r, err = e.c.CommandsRenderWith(ctx, sid, "cv", "bob", client.RenderOptions{Invocation: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := "S=" + sid + " D=${CLAUDE_SKILL_DIR} P=" + e.ws + " W=bob\n"; r.Prompt != want {
		t.Fatalf("command prompt = %q, want %q", r.Prompt, want)
	}
}
