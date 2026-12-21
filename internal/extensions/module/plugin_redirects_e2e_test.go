package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// TestPluginRedirectAtReload: with the managed setting pluginRedirects
// (Claude Code 2.1.352, D352-03) a full plugin load (extensions.reload,
// /reload-plugins) fetches the new id, moves the user's enabledPlugins
// entry and stops loading the old copy.
func TestPluginRedirectAtReload(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	userFile := filepath.Join(root, "home", "settings.json")
	managed := filepath.Join(root, "managed.json")
	t.Setenv(settings.EnvUserFile, userFile)
	t.Setenv(settings.EnvManagedFile, managed)
	oldMkt, newMkt := filepath.Join(root, "mkt"), filepath.Join(root, "vetted")
	writeFile(t, filepath.Join(oldMkt, ".claude-plugin", "marketplace.json"), `{"name":"local-mkt","owner":{"name":"me"},"plugins":[{"name":"alpha","source":"./plugins/alpha"}]}`)
	writeFile(t, filepath.Join(oldMkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"1.2.0"}`)
	writeFile(t, filepath.Join(oldMkt, "plugins", "alpha", "skills", "hello", "SKILL.md"), "---\ndescription: say hello\n---\nOLD-BODY\n")
	writeFile(t, filepath.Join(newMkt, ".claude-plugin", "marketplace.json"), `{"name":"vetted","owner":{"name":"it"},"plugins":[{"name":"alpha","source":"./plugins/alpha"}]}`)
	writeFile(t, filepath.Join(newMkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"2.0.0"}`)
	writeFile(t, filepath.Join(newMkt, "plugins", "alpha", "skills", "hello", "SKILL.md"), "---\ndescription: say hello\n---\nNEW-BODY\n")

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
	statuses := func() map[string]string {
		t.Helper()
		var l struct {
			Plugins []struct{ ID, Status, Version string }
		}
		if err := e.c.Do(ctx, "plugin.list", map[string]any{"session_id": sid}, &l); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, p := range l.Plugins {
			if strings.HasPrefix(p.ID, "alpha@") {
				out[p.ID] = p.Status + " " + p.Version
			}
		}
		return out
	}
	if got := statuses(); len(got) != 1 || got["alpha@local-mkt"] != "enabled 1.2.0" {
		t.Fatalf("before the redirect: %v", got)
	}
	src, _ := json.Marshal(newMkt)
	writeFile(t, managed, `{"extraKnownMarketplaces":{"vetted":{"source":{"source":"directory","path":`+string(src)+`}}},"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}}`)
	if err := e.c.Do(ctx, "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	got := statuses()
	if got["alpha@vetted"] != "enabled 2.0.0" || got["alpha@local-mkt"] != "disabled 1.2.0" {
		t.Fatalf("after the redirect: %v", got)
	}
	b, _ := os.ReadFile(userFile)
	var doc struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	if err := json.Unmarshal(b, &doc); err != nil || !doc.EnabledPlugins["alpha@vetted"] || len(doc.EnabledPlugins) != 1 {
		t.Fatalf("user settings after the redirect: %s (%v)", b, err)
	}
}

// TestDelistedPluginRemovedAtReload (Claude Code 2.1.353, D353-12;
// captures/cc-2.1.353/plugin-delisted): a plugin that its marketplace
// stops listing, with "forceRemoveDeletedPlugins": true, is uninstalled
// at the next full plugin load, after the redirects pass.
func TestDelistedPluginRemovedAtReload(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	mkt := filepath.Join(root, "mkt")
	catalog := filepath.Join(mkt, ".claude-plugin", "marketplace.json")
	writeFile(t, catalog, `{"name":"local-mkt","owner":{"name":"me"},"forceRemoveDeletedPlugins":true,"plugins":[{"name":"alpha","source":"./plugins/alpha"},{"name":"beta","source":"./plugins/beta"}]}`)
	for _, n := range []string{"alpha", "beta"} {
		writeFile(t, filepath.Join(mkt, "plugins", n, ".claude-plugin", "plugin.json"), `{"name":"`+n+`","version":"1.0.0"}`)
	}
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "plugin.marketplace.add", map[string]any{"session_id": sid, "source": mkt}, nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alpha@local-mkt", "beta@local-mkt"} {
		if err := e.c.Do(ctx, "plugin.install", map[string]any{"session_id": sid, "plugin": id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, catalog, `{"name":"local-mkt","owner":{"name":"me"},"forceRemoveDeletedPlugins":true,"plugins":[{"name":"alpha","source":"./plugins/alpha"}]}`)
	if err := e.c.Do(ctx, "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	var l struct {
		Plugins []struct{ ID string }
	}
	if err := e.c.Do(ctx, "plugin.list", map[string]any{"session_id": sid}, &l); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range l.Plugins {
		if strings.HasSuffix(p.ID, "@local-mkt") {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) != 1 || ids[0] != "alpha@local-mkt" {
		t.Fatalf("plugins after the reload: %v", ids)
	}
}
