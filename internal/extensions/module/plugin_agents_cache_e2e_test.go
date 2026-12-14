package extmodule_test

import (
	"context"
	"os"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

// OWN-059: a session keeps its plugins' agent definitions as it first
// read them, as Claude Code keeps them from start-up: an agent file
// edited or deleted afterwards changes nothing in that session until
// /reload-plugins (extensions.reload); a session started after the edit
// reads the files as they are.
func TestPluginAgentsHeldUntilReload(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/plugins/kit/plugin.json":      `{"name":"kit"}`,
		"~/plugins/kit/agents/scout.md":  "---\nname: scout\ndescription: Scout v1\n---\nSCOUT-V1\n",
		"~/plugins/kit/agents/helper.md": "---\nname: helper\ndescription: Helps\n---\nHELPER\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "kit", Scope: "user"}); err != nil {
		t.Fatal(err)
	}
	// The /plugin menu closing after a switch runs /reload-plugins.
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	defs := func(sid string) map[string]client.AgentDefinition {
		t.Helper()
		set, err := e.c.AgentDefinitions(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]client.AgentDefinition{}
		for _, d := range set.Definitions {
			if d.Source == "plugin" {
				out[d.Name] = d
			}
		}
		return out
	}
	if d := defs(sid); d["kit:scout"].Description != "Scout v1" || d["kit:helper"].Name == "" {
		t.Fatalf("plugin agents at the start = %+v", d)
	}

	e.write("~/plugins/kit/agents/scout.md", "---\nname: scout\ndescription: Scout v2\n---\nSCOUT-V2\n")
	if err := os.Remove(e.path("~/plugins/kit/agents/helper.md")); err != nil {
		t.Fatal(err)
	}
	if d := defs(sid); d["kit:scout"].Description != "Scout v1" || d["kit:helper"].Name == "" {
		t.Fatalf("the session took up edited files before /reload-plugins: %+v", d)
	}
	// Another session starts with the files as they are now.
	other := e.session(e.c, "admin")
	if d := defs(other); d["kit:scout"].Description != "Scout v2" || d["kit:helper"].Name != "" {
		t.Fatalf("a new session's plugin agents = %+v", d)
	}

	// /reload-plugins reads them again: the edited plugin waits for a
	// new review (sxh pins a user plugin's reviewed content, EXT-14);
	// once enabled again, its agents are the files as they are.
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if d := defs(sid); len(d) != 0 {
		t.Fatalf("plugin agents of a changed plugin after /reload-plugins = %+v", d)
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "kit", Scope: "user"}); err != nil {
		t.Fatal(err)
	}
	if d := defs(sid); len(d) != 0 {
		t.Fatalf("enabling took effect before /reload-plugins: %+v", d)
	}
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if d := defs(sid); d["kit:scout"].Description != "Scout v2" || d["kit:helper"].Name != "" {
		t.Fatalf("plugin agents after /reload-plugins = %+v", d)
	}
}

// OWN-059 for a session's own plugins (--plugin-dir): held the same way.
func TestSessionPluginAgentsHeldUntilReload(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"dirs/kit/.claude-plugin/plugin.json": `{"name":"kit"}`,
		"dirs/kit/agents/scout.md":            "---\nname: scout\ndescription: Scout v1\n---\nSCOUT-V1\n",
	}, nil)
	ctx := context.Background()
	start := func() string {
		sid := e.session(e.c, "admin")
		if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "plugin_dirs": e.path("dirs/kit")}, nil); err != nil {
			t.Fatal(err)
		}
		return sid
	}
	scout := func(sid string) string {
		t.Helper()
		set, err := e.c.AgentDefinitions(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range set.Definitions {
			if d.Name == "kit:scout" {
				return d.Description
			}
		}
		return ""
	}
	sid := start()
	if got := scout(sid); got != "Scout v1" {
		t.Fatalf("kit:scout = %q", got)
	}
	e.write("dirs/kit/agents/scout.md", "---\nname: scout\ndescription: Scout v2\n---\nSCOUT-V2\n")
	if got := scout(sid); got != "Scout v1" {
		t.Fatalf("kit:scout before /reload-plugins = %q", got)
	}
	if got := scout(start()); got != "Scout v2" {
		t.Fatalf("a new session's kit:scout = %q", got)
	}
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if got := scout(sid); got != "Scout v2" {
		t.Fatalf("kit:scout after /reload-plugins = %q", got)
	}
	if err := os.Remove(e.path("dirs/kit/agents/scout.md")); err != nil {
		t.Fatal(err)
	}
	if got := scout(sid); got != "Scout v2" {
		t.Fatalf("a deleted agent left before /reload-plugins: %q", got)
	}
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if got := scout(sid); got != "" {
		t.Fatalf("a deleted agent after /reload-plugins = %q", got)
	}
}
