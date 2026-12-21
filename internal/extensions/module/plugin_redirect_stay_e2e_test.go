package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// TestPluginRedirectStaysWhereOnlyManagedHooksRun: Claude Code 2.1.352
// (D352-03, the pluginRedirects schema description): until managed
// enabledPlugins sets the new id too, a plugin that managed
// enabledPlugins enables keeps its old id in a session where only
// managed plugins' hooks may run (safe mode, allowManagedHooksOnly, …),
// while an ordinary session of the same workspace loads the new id.
func TestPluginRedirectStaysWhereOnlyManagedHooksRun(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	userFile := filepath.Join(root, "home", "settings.json")
	managed := filepath.Join(root, "managed.json")
	t.Setenv(settings.EnvUserFile, userFile)
	t.Setenv(settings.EnvManagedFile, managed)
	oldMkt, newMkt := filepath.Join(root, "mkt"), filepath.Join(root, "vetted")
	writeFile(t, filepath.Join(oldMkt, ".claude-plugin", "marketplace.json"), `{"name":"local-mkt","owner":{"name":"me"},"plugins":[{"name":"alpha","source":"./plugins/alpha"}]}`)
	writeFile(t, filepath.Join(oldMkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"1.2.0"}`)
	writeFile(t, filepath.Join(oldMkt, "plugins", "alpha", "skills", "hello-old", "SKILL.md"), "---\ndescription: old copy\n---\nOLD\n")
	writeFile(t, filepath.Join(newMkt, ".claude-plugin", "marketplace.json"), `{"name":"vetted","owner":{"name":"it"},"plugins":[{"name":"alpha","source":"./plugins/alpha"}]}`)
	writeFile(t, filepath.Join(newMkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"2.0.0"}`)
	writeFile(t, filepath.Join(newMkt, "plugins", "alpha", "skills", "hello-new", "SKILL.md"), "---\ndescription: vetted copy\n---\nNEW\n")
	oldSrc, _ := json.Marshal(oldMkt)
	newSrc, _ := json.Marshal(newMkt)
	managedDoc := func(extra string) {
		writeFile(t, managed, `{"extraKnownMarketplaces":{
		  "local-mkt":{"source":{"source":"directory","path":`+string(oldSrc)+`}},
		  "vetted":{"source":{"source":"directory","path":`+string(newSrc)+`}}},
		 "enabledPlugins":{"alpha@local-mkt":true}`+extra+`}`)
	}
	managedDoc("")

	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	for _, src := range []string{oldMkt, newMkt} {
		if err := e.c.Do(ctx, "plugin.marketplace.add", map[string]any{"session_id": sid, "source": src}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.c.Do(ctx, "plugin.install", map[string]any{"session_id": sid, "plugin": "alpha@local-mkt"}, nil); err != nil {
		t.Fatal(err)
	}
	// Only the managed settings enable the plugin.
	var user map[string]any
	b, _ := os.ReadFile(userFile)
	if err := json.Unmarshal(b, &user); err != nil {
		t.Fatal(err)
	}
	delete(user, "enabledPlugins")
	writeFile(t, userFile, mustJSON(user))

	skills := func(sid string) string {
		t.Helper()
		l, err := e.c.SkillsList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range l.Skills {
			if strings.HasPrefix(s.Name, "alpha:") {
				out = append(out, s.Name)
			}
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}
	if got := skills(sid); got != "alpha:hello-old" {
		t.Fatalf("before the redirect: %q", got)
	}

	// The redirect: the next full load fetches the new id.
	managedDoc(`,"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}`)
	if err := e.c.Do(ctx, "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	if got := skills(sid); got != "alpha:hello-new" {
		t.Fatalf("an ordinary session after the redirect: %q", got)
	}

	// A safe-mode session of the same workspace keeps the old id.
	safe := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": safe, "reduced_mode": "safe"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := skills(safe); got != "alpha:hello-old" {
		t.Fatalf("a safe-mode session: %q, want the old id", got)
	}
	// plugin.list of that session shows what it loads.
	var l struct {
		Plugins []struct{ ID, Status string }
	}
	if err := e.c.Do(ctx, "plugin.list", map[string]any{"session_id": safe}, &l); err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, p := range l.Plugins {
		listed[p.ID] = p.Status
	}
	if listed["alpha@local-mkt"] != "enabled" || listed["alpha@vetted"] != "disabled" {
		t.Fatalf("plugin.list of the safe-mode session: %v", listed)
	}
	if got := skills(sid); got != "alpha:hello-new" {
		t.Fatalf("the ordinary session next to it: %q", got)
	}

	// allowManagedHooksOnly makes every session one where only managed
	// plugins' hooks run.
	managedDoc(`,"allowManagedHooksOnly":true,"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}`)
	if got := eventually(func() string { return skills(sid) }, "alpha:hello-old"); got != "alpha:hello-old" {
		t.Fatalf("with allowManagedHooksOnly: %q, want the old id", got)
	}

	// Once managed enabledPlugins sets the new id too, it moves there.
	writeFile(t, managed, `{"extraKnownMarketplaces":{
	  "local-mkt":{"source":{"source":"directory","path":`+string(oldSrc)+`}},
	  "vetted":{"source":{"source":"directory","path":`+string(newSrc)+`}}},
	 "enabledPlugins":{"alpha@local-mkt":true,"alpha@vetted":true},"allowManagedHooksOnly":true,
	 "pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}}`)
	if got := eventually(func() string { return skills(sid) }, "alpha:hello-new"); got != "alpha:hello-new" {
		t.Fatalf("with the new id in managed enabledPlugins: %q", got)
	}
}

// eventually polls get until it returns want (the daemon sees a
// settings file change after its watcher's delay) and returns the last
// value.
func eventually(get func() string, want string) string {
	deadline := time.Now().Add(15 * time.Second)
	for {
		got := get()
		if got == want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(50 * time.Millisecond)
	}
}
