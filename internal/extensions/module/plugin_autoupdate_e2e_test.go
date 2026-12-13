package extmodule_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Marketplace auto-update (knowledge 07; Claude Code 2.1.337 uKe, te,
// H, Pt): plugin.marketplace.update with auto_update records the
// switch, plugin.marketplace.list shows it, and the first session of a
// workspace starts the pass: the plugin is updated and the workspace's
// sessions are told with Claude Code's notice.
func TestPluginAutoUpdate(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	mkt := filepath.Join(root, "mkt")
	manifest := filepath.Join(mkt, "plugins", "alpha", ".claude-plugin", "plugin.json")
	writeFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"auto-mkt","owner":{"name":"me"},"plugins":[{"name":"alpha","source":"./plugins/alpha"}]}`)
	writeFile(t, manifest, `{"name":"alpha","version":"1.0.0"}`)
	writeFile(t, filepath.Join(mkt, "plugins", "alpha", "skills", "hello", "SKILL.md"), "---\ndescription: say hello\n---\nHello.\n")
	// The managed pluginTrustMessage goes with plugin.list (09).
	writeFile(t, filepath.Join(root, "managed.json"), `{"pluginTrustMessage":" Ask IT first. "}`)
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	do := func(method string, params map[string]any, out any) {
		t.Helper()
		if err := e.c.Do(ctx, method, params, out); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	do("plugin.marketplace.add", map[string]any{"session_id": sid, "source": mkt}, nil)
	do("plugin.install", map[string]any{"session_id": sid, "plugin": "alpha@auto-mkt"}, nil)
	type listed struct {
		Marketplaces []struct {
			Name       string `json:"name"`
			AutoUpdate bool   `json:"auto_update"`
		} `json:"marketplaces"`
		AutoUpdated *struct {
			ID      string   `json:"id"`
			Plugins []string `json:"plugins"`
			Notice  string   `json:"notice"`
			Suffix  string   `json:"suffix"`
			Applied bool     `json:"applied"`
		} `json:"auto_updated"`
	}
	list := func(sid string) listed {
		t.Helper()
		var l listed
		do("plugin.marketplace.list", map[string]any{"session_id": sid}, &l)
		return l
	}
	if l := list(sid); len(l.Marketplaces) != 1 || l.Marketplaces[0].AutoUpdate || l.AutoUpdated != nil {
		t.Fatalf("before the switch: %+v", l)
	}
	if err := e.c.Do(ctx, "plugin.marketplace.update", map[string]any{"session_id": sid, "auto_update": true}, nil); rpcCode(err) != -32602 {
		t.Fatalf("auto_update without a name: %v", err)
	}
	do("plugin.marketplace.update", map[string]any{"session_id": sid, "name": "auto-mkt", "auto_update": true}, nil)
	if l := list(sid); !l.Marketplaces[0].AutoUpdate {
		t.Fatalf("after the switch: %+v", l)
	}
	// A new version is published; the daemon starts again and the
	// workspace's first session runs the pass.
	writeFile(t, manifest, `{"name":"alpha","version":"1.1.0"}`)
	e.d.Restart(t)
	e.c = e.d.Client(t)
	if _, err := e.c.SessionAttach(ctx, sid, "admin"); err != nil {
		t.Fatal(err)
	}
	stream, err := e.c.Subscribe(ctx, sid, 0, 256)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Unsubscribe()
	if _, err := e.c.SkillsList(ctx, sid); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	var l listed
	for {
		if l = list(sid); l.AutoUpdated != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if u := l.AutoUpdated; u == nil || len(u.Plugins) != 1 || u.Plugins[0] != "alpha@auto-mkt" || u.Notice != "Plugin updated: alpha" ||
		u.Suffix != " · reloaded for this session" || !u.Applied || u.ID == "" {
		t.Fatalf("auto_updated = %+v", l.AutoUpdated)
	}
	var pl struct {
		TrustMessage string `json:"trust_message"`
		Plugins      []struct {
			ID      string `json:"id"`
			Version string `json:"version"`
		} `json:"plugins"`
	}
	do("plugin.list", map[string]any{"session_id": sid}, &pl)
	found := false
	for _, p := range pl.Plugins {
		found = found || (p.ID == "alpha@auto-mkt" && p.Version == "1.1.0")
	}
	if !found {
		t.Fatalf("plugin.list after the pass = %+v", pl.Plugins)
	}
	if pl.TrustMessage != "Ask IT first." {
		t.Fatalf("trust_message = %q", pl.TrustMessage)
	}
	// The session is told; the event is repeated for a client that was
	// not listening yet.
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case env, ok := <-stream.C:
			if !ok {
				t.Fatal("stream closed")
			}
			if env.Type != "extensions.reloaded" {
				continue
			}
			var p struct {
				Reason      string `json:"reason"`
				AutoUpdated struct {
					Notice string `json:"notice"`
					Suffix string `json:"suffix"`
				} `json:"auto_updated"`
			}
			if json.Unmarshal(env.Payload, &p) != nil || p.Reason != "plugin_autoupdate" {
				continue
			}
			if p.AutoUpdated.Notice != "Plugin updated: alpha" || p.AutoUpdated.Suffix != " · reloaded for this session" {
				t.Fatalf("extensions.reloaded = %s", env.Payload)
			}
			return
		case <-tick.C:
			_, _ = e.c.SkillsList(ctx, sid)
		case <-timeout:
			t.Fatal("no extensions.reloaded of reason plugin_autoupdate")
		}
	}
}
