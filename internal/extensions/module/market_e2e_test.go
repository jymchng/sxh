package extmodule_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// TestPluginMarketplaceInstallAndSkillUsage: a marketplace in a folder is
// added, its plugin installed and listed with plugin.list (Claude Code
// 2.1.339's files and texts are covered in internal/plugins/market); the
// plugin's skill then runs and skills.list counts the run (skillUsage in
// the global state file, as Claude Code).
func TestPluginMarketplaceInstallAndSkillUsage(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	mkt := filepath.Join(root, "mkt")
	writeFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"local-mkt","owner":{"name":"me"},"plugins":[
	 {"name":"alpha","source":"./plugins/alpha","description":"Alpha plugin","author":{"name":"A"}}]}`)
	writeFile(t, filepath.Join(mkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"1.2.0","description":"Alpha plugin"}`)
	writeFile(t, filepath.Join(mkt, "plugins", "alpha", "skills", "hello", "SKILL.md"), "---\ndescription: say hello\n---\nHELLO-BODY\n")

	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	var added struct{ Name, Scope, Message string }
	if err := e.c.Do(ctx, "plugin.marketplace.add", map[string]any{"session_id": sid, "source": mkt}, &added); err != nil || added.Name != "local-mkt" {
		t.Fatalf("marketplace.add = %+v, %v", added, err)
	}
	type row struct {
		ID, Name, Version, Author, Scope string
		Installed                        bool
	}
	type list struct {
		Plugins      []struct{ ID, Status string }
		Marketplaces []struct {
			Name    string
			Plugins []row
		}
	}
	var l list
	if err := e.c.Do(ctx, "plugin.list", map[string]any{"session_id": sid}, &l); err != nil {
		t.Fatal(err)
	}
	if len(l.Marketplaces) != 1 || len(l.Marketplaces[0].Plugins) != 1 || l.Marketplaces[0].Plugins[0].ID != "alpha@local-mkt" ||
		l.Marketplaces[0].Plugins[0].Installed || l.Marketplaces[0].Plugins[0].Author != "A" {
		t.Fatalf("plugin.list marketplaces = %+v", l.Marketplaces)
	}
	var inst struct {
		ID, Scope, Version, Message string
		Already                     bool
	}
	if err := e.c.Do(ctx, "plugin.install", map[string]any{"session_id": sid, "plugin": "alpha@local-mkt"}, &inst); err != nil ||
		inst.ID != "alpha@local-mkt" || inst.Scope != "user" || inst.Version != "1.2.0" || !strings.Contains(inst.Message, "Successfully installed plugin: alpha@local-mkt (scope: user)") {
		t.Fatalf("plugin.install = %+v, %v", inst, err)
	}
	l = list{}
	if err := e.c.Do(ctx, "plugin.list", map[string]any{"session_id": sid}, &l); err != nil {
		t.Fatal(err)
	}
	if !l.Marketplaces[0].Plugins[0].Installed || l.Marketplaces[0].Plugins[0].Scope != "user" {
		t.Fatalf("after install: %+v", l.Marketplaces)
	}
	enabled := false
	for _, p := range l.Plugins {
		enabled = enabled || (p.ID == "alpha@local-mkt" && p.Status == "enabled")
	}
	if !enabled {
		t.Fatalf("plugins = %+v", l.Plugins)
	}

	sk, ok := skillMap(t, e, sid)["alpha:hello"]
	if !ok || sk.UsageCount != 0 || sk.LastUsedAt != 0 {
		t.Fatalf("skills.list alpha:hello = %+v (%v)", sk, ok)
	}
	// The user types /alpha:hello: counted (Claude Code's
	// processPromptSlashCommand); the model's run within the minute
	// is not counted again (one write a minute per skill).
	var r struct{ Prompt string }
	if err := e.c.Do(context.Background(), "commands.render", map[string]any{"session_id": sid, "name": "alpha:hello", "invocation": true}, &r); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the typed skill is counted", func() bool { return skillMap(t, e, sid)["alpha:hello"].UsageCount == 1 })
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "use", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{skillCall("s1", "alpha:hello", "")}},
		{Text: []string{"done"}},
	}}}})
	if tr := e.run(e.c, sid, "say hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "the skill run is counted", func() bool { return skillMap(t, e, sid)["alpha:hello"].UsageCount == 1 })
	if sk := skillMap(t, e, sid)["alpha:hello"]; sk.LastUsedAt == 0 {
		t.Fatalf("usage = %+v", sk)
	}
	// pluginUsage (Claude Code's key): seeded when listed enabled, counted
	// when the plugin's skill runs: the typed run and the model's.
	usage := func() (int, int64) {
		var res struct {
			Plugins []struct {
				ID         string
				UsageCount int   `json:"usage_count"`
				LastUsedAt int64 `json:"last_used_at"`
			}
		}
		if err := e.c.Do(ctx, "plugin.list", map[string]any{"session_id": sid}, &res); err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Plugins {
			if p.ID == "alpha@local-mkt" {
				return p.UsageCount, p.LastUsedAt
			}
		}
		return -1, 0
	}
	waitFor(t, "the plugin's use is counted", func() bool { n, at := usage(); return n == 2 && at > 0 })
	g, err := sxhhome.Default().ReadGlobal()
	var stored map[string]struct{ UsageCount int }
	if err != nil || json.Unmarshal(g.Raw("pluginUsage"), &stored) != nil || stored["alpha@local-mkt"].UsageCount != 2 {
		t.Fatalf("pluginUsage = %s, %v", g.Raw("pluginUsage"), err)
	}
}
