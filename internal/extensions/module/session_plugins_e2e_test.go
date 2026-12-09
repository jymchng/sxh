package extmodule_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// CONF-147: --plugin-dir (session config plugin_dirs) loads a plugin
// for one session only, without `sxh plugin enable`: its commands and
// agents; a folder of plugins loads each child. Another session of the
// workspace does not see it.
func TestSessionPluginDirs(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{}, nil)
	dir := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("one/.claude-plugin/plugin.json", `{"name":"one"}`)
	write("one/commands/hello.md", "---\ndescription: Say hello\n---\nHELLO\n")
	write("one/agents/scout.md", "---\nname: scout\ndescription: Scouts\n---\nSCOUT\n")
	write("many/two/plugin.json", `{"name":"two"}`)
	write("many/two/commands/bye.md", "---\ndescription: Say bye\n---\nBYE\n")
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid,
		"plugin_dirs": filepath.Join(dir, "one") + "\n" + filepath.Join(dir, "many")}, nil); err != nil {
		t.Fatal(err)
	}
	list, err := ownCommands(e.c.CommandsList(ctx, sid))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, c := range list.Commands {
		names[c.Name] = true
	}
	if !names["one:hello"] || !names["two:bye"] {
		t.Fatalf("commands: %+v", list.Commands)
	}
	defs, err := e.c.AgentDefinitions(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range defs.Definitions {
		found = found || d.Name == "one:scout"
	}
	if !found {
		t.Fatalf("agents: %+v", defs.Definitions)
	}
	// plugin.list lists the session's plugins, enabled, at scope
	// "session" (the print-mode system/init lists them).
	var pl struct {
		Plugins []struct{ Name, Scope, Status string } `json:"plugins"`
	}
	if err := e.c.Do(ctx, "plugin.list", map[string]any{"session_id": sid}, &pl); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, p := range pl.Plugins {
		seen[p.Name] = p.Scope + "/" + p.Status
	}
	if seen["one"] != "session/enabled" || seen["two"] != "session/enabled" {
		t.Fatalf("plugin.list: %+v", pl.Plugins)
	}
	other := e.session(e.c, "controller")
	if l, _ := e.c.CommandsList(ctx, other); l != nil {
		for _, c := range l.Commands {
			// The built-in workflow and the bundled skill are everyone's.
			if c.Source != "workflow" && c.Source != "bundled" {
				t.Fatalf("another session sees %+v", l.Commands)
			}
		}
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "plugin_dirs": "relative/dir"}, nil); err == nil {
		t.Fatal("a relative directory was accepted")
	}
}
