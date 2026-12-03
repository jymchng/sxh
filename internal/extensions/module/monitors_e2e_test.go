package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestPluginMonitors (BG-20): an enabled plugin's monitors.json entries
// start with the session ("always"), are not started twice, are re-armed
// by extensions.reload once ended, and an on-skill-invoke entry starts
// the first time its skill is used. They have no deadline and run in the
// workspace with the plugin root substituted.
func TestPluginMonitors(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{
		modules: func() []application.Module { return []application.Module{&application.ProcsModule{}} },
		files: map[string]string{
			"~/plugins/watch/plugin.json":            `{"name":"watch","version":"1.0.0","description":"Watchers"}`,
			"~/plugins/watch/skills/deploy/SKILL.md": "---\ndescription: Deploy\n---\nDEPLOY-SKILL\n",
			"~/plugins/watch/monitors/monitors.json": `[
				{"name": "ticker", "command": "sleep 30 # ${CLAUDE_PLUGIN_ROOT}", "description": "plugin ticker"},
				{"name": "deploys", "command": "sleep 30", "description": "deploy watch", "when": "on-skill-invoke:deploy"},
				{"name": "", "command": "true", "description": "nameless"}
			]`,
		},
		configure: func(c *config.Config) {
			c.Monitors.BatchWindow = config.Duration(100_000_000)
		},
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	rep, err := e.c.PluginValidate(ctx, e.path("~/plugins/watch"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Counts["monitor"] != 2 || !strings.Contains(strings.Join(rep.Errors, "\n"), "name is required") {
		t.Fatalf("validate: counts %v errors %v", rep.Counts, rep.Errors)
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "watch", Scope: "user", Digest: rep.Digest}); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{OnExhausted: "echo", Rules: []fake.Rule{{
		Name: "skill", Match: "^use deploy",
		Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{{ID: "c_sk", Name: "skill", Args: json.RawMessage(`{"name":"watch:deploy"}`)}}}, {Text: []string{"done"}}},
	}}})
	monitors := func() []client.Monitor {
		list, err := e.c.MonitorList(ctx, client.MonitorListOptions{SessionID: sid})
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	active := func(desc string) int {
		n := 0
		for _, m := range monitors() {
			if m.Description == desc && m.State == "active" {
				n++
			}
		}
		return n
	}

	e.run(e.c, sid, "hello")
	waitFor(t, "the always monitor", func() bool { return active("plugin ticker") == 1 })
	m := monitors()[0]
	if m.DeadlineAt != nil || !strings.Contains(m.Command, e.path("~/plugins/watch")) || active("deploy watch") != 0 {
		t.Fatalf("plugin monitor: %+v", m)
	}
	// A reload while it runs does not start a second one.
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if n := active("plugin ticker"); n != 1 {
		t.Fatalf("%d ticker monitors after reload", n)
	}
	// Stopped, it is re-armed by the next reload.
	if _, err := e.c.MonitorStop(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stop", func() bool { return active("plugin ticker") == 0 })
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the re-armed monitor", func() bool { return active("plugin ticker") == 1 })

	// The skill starts its monitor once.
	e.run(e.c, sid, "use deploy")
	waitFor(t, "the on-skill-invoke monitor", func() bool { return active("deploy watch") == 1 })
	e.run(e.c, sid, "use deploy again")
	if n := active("deploy watch"); n != 1 {
		t.Fatalf("%d deploy monitors", n)
	}
}
