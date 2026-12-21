package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestPluginWorkflowsInTheSession (Claude Code 2.1.353, captures/
// cc-2.1.353/plugin-workflows): an enabled plugin's workflows are the
// session's named workflows "<plugin>:<meta.name>", listed between the
// built-in ones and the saved ones; a listed .js file of the manifest
// loads, a file named in `commands` loads as one command.
func TestPluginWorkflowsInTheSession(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/plugins/kit/plugin.json":           `{"name":"kit","workflows":["./wf","./extra/single.js"],"commands":["./one/only.md"]}`,
		"~/plugins/kit/wf/alpha.js":           "export const meta = { name: 'alpha', description: 'Alpha flow' }\nreturn 1\n",
		"~/plugins/kit/wf/nometa.js":          "return 1\n",
		"~/plugins/kit/extra/single.js":       "export const meta = { name: 'single', description: 'One file' }\nreturn 2\n",
		"~/plugins/kit/one/only.md":           "---\ndescription: The only command\n---\nONLY-TEMPLATE\n",
		"~/plugins/kit/commands/notlisted.md": "---\ndescription: replaced by the list\n---\nx\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": "bypassPermissions"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "kit", Scope: "user"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"name": "nope"})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "wf", Match: "^find the workflow$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "w1", Name: "Workflow", Args: args}, skillCall("s1", "kit:only", "")}},
			{Text: []string{"done"}},
		}},
	}})
	if tr := e.run(e.c, sid, "find the workflow"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("wf")
	got := reqText(reqs[len(reqs)-1])
	for _, want := range []string{
		`Workflow \"nope\" not found. Available: deep-research, kit:alpha, kit:single`,
		"ONLY-TEMPLATE",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("results lack %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "kit:nometa") || strings.Contains(got, "kit:notlisted") {
		t.Fatalf("a script with no meta or an unlisted command loaded:\n%s", got)
	}
}
