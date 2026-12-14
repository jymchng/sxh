package extmodule_test

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// The prompt-cache gate of /reload-plugins (Claude Code 2.1.337 uAe,
// ne, C6l; knowledge 11): a change of the plugin MCP servers is held
// for a conversation that sends its tool definitions in full and has
// made a request, extensions.reload with hold_on_cache_impact answers
// held with Claude Code's warning, and force applies it.
func TestReloadPluginsCacheGate(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{files: toolkitFiles(), modules: func() []application.Module { return []application.Module{application.NewAgentsModule()} }}) // tool search is off in this environment
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	rep, err := e.c.PluginValidate(ctx, e.path("~/plugins/toolkit"))
	if err != nil {
		t.Fatal(err)
	}
	servers := func() []string {
		ml, err := e.c.MCPList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range ml.Servers {
			out = append(out, s.Name)
		}
		return out
	}
	type reloaded struct {
		Held        bool   `json:"held"`
		Warning     string `json:"warning"`
		CacheImpact struct {
			Added   []string `json:"mcp_servers_added"`
			Removed []string `json:"mcp_servers_removed"`
		} `json:"cache_impact"`
		Counts struct {
			MCPServers int `json:"mcp_servers"`
		} `json:"counts"`
	}
	reload := func(params map[string]any) reloaded {
		t.Helper()
		params["session_id"] = sid
		var r reloaded
		if err := e.c.Do(ctx, "extensions.reload", params, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	// The conversation makes a request: it has a cache to lose.
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "any", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}}}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "toolkit", Scope: "user", Digest: rep.Digest}); err != nil {
		t.Fatal(err)
	}
	if got := servers(); len(got) != 0 {
		t.Fatalf("the plugin's MCP server was applied to a warm conversation: %v", got)
	}
	// OWN-061: nothing of the plugin applies while held: commands,
	// skills, agents, hooks (Claude Code does not reload at all).
	parts := func() (commands, agents, hooks int) {
		t.Helper()
		cl, err := ownCommands(e.c.CommandsList(ctx, sid))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cl.Commands {
			if c.Plugin == "toolkit" {
				commands++
			}
		}
		defs, err := e.c.AgentDefinitions(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range defs.Definitions {
			if d.Name == "toolkit:helper" {
				agents++
			}
		}
		hl, err := e.c.HooksList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hl.Hooks {
			if h.Scope == "plugin" {
				hooks++
			}
		}
		return
	}
	if c, a, h := parts(); c+a+h != 0 {
		t.Fatalf("held plugin applied: %d commands, %d agents, %d hooks", c, a, h)
	}
	r := reload(map[string]any{"hold_on_cache_impact": true})
	const warning = "This reload changes MCP tools (db) — your next message will re-read the whole conversation instead of using the cache. Run /reload-plugins --force to apply."
	if !r.Held || r.Warning != warning || len(r.CacheImpact.Added) != 1 || r.CacheImpact.Added[0] != "db" || len(r.CacheImpact.Removed) != 0 {
		t.Fatalf("held reload = %+v", r)
	}
	if got := servers(); len(got) != 0 {
		t.Fatalf("a held reload applied the change: %v", got)
	}
	if c, a, h := parts(); c+a+h != 0 {
		t.Fatalf("a held reload applied the plugin: %d commands, %d agents, %d hooks", c, a, h)
	}
	if r := reload(map[string]any{"hold_on_cache_impact": true, "force": true}); r.Held || r.Warning != "" || r.Counts.MCPServers != 1 {
		t.Fatalf("forced reload = %+v", r)
	}
	if got := servers(); len(got) != 1 || got[0] != "plugin_toolkit_db" {
		t.Fatalf("after --force: %v", got)
	}
	if c, a, h := parts(); c == 0 || a != 1 || h == 0 {
		t.Fatalf("after --force: %d commands, %d agents, %d hooks", c, a, h)
	}

	// Removing the server is held the same way; a reload without
	// hold_on_cache_impact (the method as it was) applies it.
	if _, err := e.c.PluginDisable(ctx, sid, "toolkit", "user"); err != nil {
		t.Fatal(err)
	}
	if got := servers(); len(got) != 1 {
		t.Fatalf("the removal was applied to a warm conversation: %v", got)
	}
	if c, a, h := parts(); c == 0 || a != 1 || h == 0 {
		t.Fatalf("a held removal took the plugin away: %d commands, %d agents, %d hooks", c, a, h)
	}
	if r := reload(map[string]any{"hold_on_cache_impact": true}); !r.Held || len(r.CacheImpact.Removed) != 1 || r.CacheImpact.Removed[0] != "db" {
		t.Fatalf("held removal = %+v", r)
	}
	if r := reload(map[string]any{}); r.Held {
		t.Fatalf("plain reload = %+v", r)
	}
	if got := servers(); len(got) != 0 {
		t.Fatalf("after the plain reload: %v", got)
	}
	if c, a, h := parts(); c+a+h != 0 {
		t.Fatalf("after the plain reload: %d commands, %d agents, %d hooks", c, a, h)
	}
}

func TestReloadCacheWarningText(t *testing.T) {
	if got := extmodule.ReloadCacheWarning([]string{"a"}, []string{"b", "c"}); got != "This reload changes MCP tools (3 MCP servers) — your next message will re-read the whole conversation instead of using the cache. Run /reload-plugins --force to apply." {
		t.Fatal(got)
	}
	if got := extmodule.ReloadCacheWarning(nil, nil); got != "" {
		t.Fatal(got)
	}
}
