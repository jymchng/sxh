package extmodule_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// ART-13, DSYNC-07: bundled skills are offered per their gate, load
// with Claude Code's text (no base directory for a text-only skill; the
// written-out folder for one with files), and a repository cannot take
// a name closed to repositories.
func TestBundledArtifactSkills(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, files: map[string]string{
		".sxh/skills/bt-closed/SKILL.md": "---\ndescription: Repo copy.\n---\nREPO-BODY\n",
	}})
	sid := e.session(e.c, "admin")
	gate := map[string]bool{sid: true}
	extensions.RegisterBundledSkill(extensions.BundledSkill{
		Skill:   extensions.Skill{Name: "bt-closed", Description: "Bundled.", ClosedToRepositories: true, Prompt: func(string) string { return "BUNDLED-BODY" }},
		Enabled: func(_ context.Context, s string) bool { return gate[s] },
	})
	extensions.RegisterBundledSkill(extensions.BundledSkill{
		Skill:   extensions.Skill{Name: "bt-files", Description: "With files.", UserInvocable: true, Prompt: func(a string) string { return "FILES-BODY " + a }},
		Files:   fstest.MapFS{"SKILL.md": {Data: []byte("x")}, "lib/run.mjs": {Data: []byte("// run")}},
		Enabled: func(_ context.Context, s string) bool { return gate[s] },
	})
	other := e.session(e.c, "admin")
	if m := skillMap(t, e, other); m["bt-files"].Name != "" || !strings.Contains(m["bt-closed"].Description, "Repo copy") {
		t.Fatalf("gate off: %+v", m)
	}
	m := skillMap(t, e, sid)
	if m["bt-closed"].Description != "Bundled." || m["bt-files"].Name == "" {
		t.Fatalf("gate on: %+v", m)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "a", Match: "^use a$", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{skillCall("b1", "bt-closed", "")}}, {Text: []string{"ok"}}}},
		{Name: "b", Match: "^use b$", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{skillCall("b2", "bt-files", "go")}}, {Text: []string{"ok"}}}},
	}})
	last := func(rule string) string {
		reqs := e.d.Fake().RequestsFor(rule)
		msgs := reqs[len(reqs)-1].Messages
		return msgs[len(msgs)-1].Blocks[1].(providers.TextBlock).Text
	}
	if tr := e.run(e.c, sid, "use a"); tr.Status != "COMPLETED" {
		t.Fatalf("turn %+v", tr)
	}
	if got := last("a"); got != "BUNDLED-BODY" {
		t.Fatalf("text-only skill: %q", got)
	}
	if tr := e.run(e.c, sid, "use b"); tr.Status != "COMPLETED" {
		t.Fatalf("turn %+v", tr)
	}
	got := last("b")
	dir, ok := strings.CutPrefix(strings.SplitN(got, "\n", 2)[0], "Base directory for this skill: ")
	if !ok || !strings.HasSuffix(got, "FILES-BODY go") {
		t.Fatalf("skill with files: %q", got)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "lib", "run.mjs")); err != nil || string(b) != "// run" {
		t.Fatalf("files not written: %v", err)
	}
}
