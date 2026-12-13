package extmodule_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// S346-21 (Claude Code 2.1.346 strings; code 2.1.337 `R4o`): a forked
// skill does not run when the definition of its agent is invalid, or
// when it is a plugin's skill whose own plugin's agent is not loaded;
// neither falls back to general-purpose.
func TestSkillForkRefusals(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	if err := os.MkdirAll(filepath.Join(root, "home", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "home", "agents", "broken.md"), []byte("---\nname: broken\ndescription: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := fullEnv(t, map[string]string{
		"~/skills/usebroken/SKILL.md":         "---\ndescription: Uses a broken agent.\ncontext: fork\nagent: broken\n---\nBROKEN-BODY\n",
		"~/plugins/kit/plugin.json":           `{"name":"kit"}`,
		"~/plugins/kit/skills/audit/SKILL.md": "---\ndescription: Audits.\ncontext: fork\nagent: kit:auditor\n---\nAUDIT-BODY\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "kit", Scope: "user"}); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "pa", Match: "^use broken$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "usebroken", "")}}, {Text: []string{"done"}}}},
		{Name: "pb", Match: "^use audit$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s2", "kit:audit", "")}}, {Text: []string{"done"}}}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	result := func(rule, prompt string) (string, bool) {
		t.Helper()
		if tr := e.run(e.c, sid, prompt); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", tr)
		}
		reqs := e.d.Fake().RequestsFor(rule)
		msgs := reqs[len(reqs)-1].Messages
		for _, b := range msgs[len(msgs)-1].Blocks {
			if tr, ok := b.(providers.ToolResultBlock); ok {
				return tr.Content, tr.IsError
			}
		}
		t.Fatalf("%s: no tool result", rule)
		return "", false
	}
	if got, isErr := result("pa", "use broken"); !isErr || got != "Skill usebroken did not run: the definition of its agent 'broken' is invalid. Fix it and start a new session." {
		t.Fatalf("invalid definition: %q (error %v)", got, isErr)
	}
	want := "Skill kit:audit did not run: it needs its plugin's agent 'kit:auditor', which is not loaded, and it won't fall back to another agent. Run /reload-plugins. If the agent is still missing, update or reinstall the plugin. If that doesn't help, ask the plugin's author to check that the agent loads and that the skill's 'agent:' line names it, including case and subfolder."
	if got, isErr := result("pb", "use audit"); !isErr || got != want {
		t.Fatalf("plugin agent missing: %q (error %v)", got, isErr)
	}
	if n := len(e.events(sid, "subagent.started")); n != 0 {
		t.Fatalf("%d subagents ran", n)
	}
	if got := extmodule.ForkAgentMissing("kit:audit", "kit:auditor", true); got != "Skill kit:audit did not run: it needs its plugin's agent 'kit:auditor', which is not loaded, and it won't fall back to another agent. Plugin agents don't load in bare mode. Relaunch with --agents defining your own agent of that exact name and the tools it may use. To use the plugin's own, restart without --bare. That also turns on the hooks and MCP servers bare mode keeps off." {
		t.Fatal(got)
	}
}
