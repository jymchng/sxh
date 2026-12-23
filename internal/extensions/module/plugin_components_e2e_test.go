package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestPluginAgentsAndCommandSkills: the agents of an enabled plugin are
// agent definitions "<plugin>:<name>" the task tool can select (without
// the permission mode the file asks for), and the plugin's commands run
// through the skill path: they are in the model's skill list and the
// skill tool loads them. Disabling the plugin removes both (EXT-13).
func TestPluginAgentsAndCommandSkills(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/plugins/kit/plugin.json":        `{"name":"kit"}`,
		"~/plugins/kit/agents/scout.md":    "---\nname: scout\ndescription: Scouts the code\npermissionMode: bypassPermissions\ntools: Read\n---\nSCOUT-SYSTEM-PROMPT\n",
		"~/plugins/kit/commands/deploy.md": "---\ndescription: Deploy it\n---\nDEPLOY-TEMPLATE to $0\n",
		"~/plugins/kit/commands/secret.md": "---\ndescription: Hidden\ndisable-model-invocation: true\n---\nSECRET-TEMPLATE\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	// Driven as by -p: the subagent runs in the foreground.
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli"}, nil); err != nil {
		t.Fatal(err)
	}

	scout := func() (client.AgentDefinition, bool) {
		defs, err := e.c.AgentDefinitions(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range defs.Definitions {
			if d.Name == "kit:scout" {
				return d, true
			}
		}
		return client.AgentDefinition{}, false
	}
	if _, ok := scout(); ok {
		t.Fatal("a disabled plugin must not provide agents")
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "kit", Scope: "user"}); err != nil {
		t.Fatal(err)
	}
	// The session's plugin agents change at /reload-plugins (OWN-059),
	// which the /plugin menu runs when it closes after a switch.
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	d, ok := scout()
	if !ok || d.Source != "plugin" || d.Description != "Scouts the code" || d.PermissionMode != "" ||
		!strings.HasSuffix(d.Path, "agents/scout.md") || !strings.Contains(strings.Join(d.Warnings, "\n"), "sets permissionMode, which is ignored for plugin agents. Use .claude/agents/ for this level of control.") {
		t.Fatalf("kit:scout = %+v (found %v)", d, ok)
	}

	taskArgs, _ := json.Marshal(map[string]any{"description": "scout it", "prompt": "CHILD scout the repo", "subagent_type": "kit:scout", "run_in_background": false})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "agent", Match: "^use the scout$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: taskArgs}}},
			{Text: []string{"agent done"}},
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{{Text: []string{"SCOUT-REPORT"}}}},
		{Name: "cmd", Match: "^use the command$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "kit:deploy", "prod"), skillCall("s2", "kit:secret", "")}},
			{Text: []string{"cmd done"}},
		}},
	}})

	if tr := e.run(e.c, sid, "use the scout"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	started := e.events(sid, "subagent.started")
	if len(started) != 1 || started[0]["subagent_type"] != "kit:scout" {
		t.Fatalf("subagent.started = %v", started)
	}
	child := e.d.Fake().RequestsFor("child")
	if len(child) != 1 || !strings.Contains(child[0].System, "SCOUT-SYSTEM-PROMPT") {
		t.Fatalf("child requests = %d", len(child))
	}
	if names := toolNames(child[0]); !contains(names, "Read") || contains(names, "Bash") {
		t.Fatalf("the agent's tool list was not applied: %v", names)
	}
	cs, err := e.c.SessionGet(ctx, started[0]["child_session_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if mode := cs.Config["permission_mode"]; mode == "bypassPermissions" {
		t.Fatalf("a plugin agent widened the permission mode: %v", cs.Config)
	}
	parent := e.d.Fake().RequestsFor("agent")
	if txt := reqText(parent[len(parent)-1]); !strings.Contains(txt, "SCOUT-REPORT") {
		t.Fatalf("parent did not get the agent's report: %.300s", txt)
	}
	if !strings.Contains(reqText(parent[0]), "kit:scout: Scouts the code") {
		t.Fatal("the task tool does not describe kit:scout")
	}

	// Plugin commands through the skill path.
	if tr := e.run(e.c, sid, "use the command"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("cmd")
	if sys := modelContext(reqs[0]); !strings.Contains(sys, "- kit:deploy: Deploy it") || strings.Contains(sys, "kit:secret") {
		t.Fatalf("skill list:\n%s", sys[strings.Index(sys, "The following skills are available for use with the Skill tool:"):])
	}
	last := reqText(reqs[len(reqs)-1])
	if !strings.Contains(last, "DEPLOY-TEMPLATE to prod") || strings.Contains(last, "SECRET-TEMPLATE") || !strings.Contains(last, `Skill kit:secret cannot be used with Skill tool due to disable-model-invocation`) {
		t.Fatalf("skill tool results: %.600s", last[strings.Index(last, `"Messages"`):])
	}
	loaded := e.events(sid, "skill.loaded")
	if len(loaded) != 1 || loaded[0]["name"] != "kit:deploy" {
		t.Fatalf("skill.loaded = %v", loaded)
	}
	// The user still runs both as /kit:name.
	if r, err := e.c.CommandsRender(ctx, sid, "kit:secret", ""); err != nil || !strings.Contains(r.Prompt, "SECRET-TEMPLATE") || r.Kind != "command" {
		t.Fatalf("render kit:secret = %+v, %v", r, err)
	}

	if _, err := e.c.PluginDisable(ctx, sid, "kit", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if _, ok := scout(); ok {
		t.Fatal("kit:scout outlived its plugin")
	}
	if tr := e.run(e.c, sid, "use the scout"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	parent = e.d.Fake().RequestsFor("agent")
	if txt := reqText(parent[len(parent)-1]); !strings.Contains(txt, `Agent type 'kit:scout' not found`) {
		t.Fatalf("task with a disabled plugin's agent: %.300s", txt[strings.Index(txt, `"Messages"`):])
	}
}
