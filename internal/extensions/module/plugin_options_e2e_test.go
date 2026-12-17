package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// Plugin options as Claude Code 2.1.351 (captures
// cc-2.1.351/r2-plugopts): plugin.json mcpServers is read with
// .mcp.json (plugin.json wins a name both declare); a server naming an
// unset ${user_config.KEY} is not started; plugin.options.set saves a
// sensitive value in the credential store (not in settings) and the
// server starts with it after a reload.
func TestPluginOptionsServers(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv(sxhhome.EnvDir, home)
	t.Setenv("SXH_CREDENTIAL_STORE", "file")
	userSettings := filepath.Join(home, "settings.json")
	t.Setenv(settings.EnvUserFile, userSettings)
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	cmd, _ := mcptest.Command()
	srv := func(cmd string, env map[string]string) map[string]any {
		return map[string]any{"command": cmd, "env": env}
	}
	both, _ := json.Marshal(map[string]any{"both": srv(cmd, map[string]string{mcptest.EnvVar: "${user_config.mode}"})})
	manifest := `{"name":"optp","userConfig":{"mode":{"type":"string","title":"Mode","sensitive":true,"required":true},
 "level":{"type":"number","title":"Level","min":1,"max":9}},"mcpServers":` + string(both) + `}`
	mcpJSON, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"both": srv(filepath.Dir(cmd)+"/./"+filepath.Base(cmd), map[string]string{mcptest.EnvVar: "1"}),
		"mj":   srv(filepath.Dir(cmd)+"/././"+filepath.Base(cmd), map[string]string{mcptest.EnvVar: "1"}),
	}})
	e := fullEnv(t, map[string]string{
		"~/plugins/optp/plugin.json": manifest,
		"~/plugins/optp/.mcp.json":   string(mcpJSON),
	}, func(c *config.Config) { allowMCP(c) })
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "optp", Scope: "user"}); err != nil {
		t.Fatal(err)
	}
	list, err := e.c.PluginList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list.Plugins {
		if p.Name == "optp" && !p.Options {
			t.Fatalf("plugin.list options: %+v", p)
		}
	}
	servers := func() (map[string]bool, []string) {
		l, err := e.c.MCPList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		up := map[string]bool{}
		for _, s := range l.Servers {
			up[s.Name] = len(s.Tools) > 0
		}
		var probs []string
		for _, p := range l.Problems {
			probs = append(probs, p.Message)
		}
		return up, probs
	}
	waitFor(t, "mj is connected", func() bool { up, _ := servers(); return up["plugin_optp_mj"] })
	up, probs := servers()
	if _, ok := up["plugin_optp_both"]; ok || !strings.Contains(strings.Join(probs, "\n"), `Plugin option "mode" isn't set. Open /plugin manage to configure it, or check that the plugin's userConfig schema declares "mode".`) {
		t.Fatalf("servers %v problems %v", up, probs)
	}

	got, err := e.c.PluginOptionsGet(ctx, sid, "optp", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Plugin != "optp@inline" || len(got.Fields) != 2 || got.Fields[0].Key != "mode" || !got.Fields[0].Sensitive || strings.Join(got.Missing, ",") != "mode" {
		t.Fatalf("get %+v", got)
	}
	str := func(s string) *string { return &s }
	if _, err := e.c.PluginOptionsSet(ctx, sid, "optp", "", map[string]*string{"mode": str("1"), "level": str("12")}); err == nil || !strings.Contains(err.Error(), "Level must be at most 9") {
		t.Fatalf("level 12: %v", err)
	}
	if _, err := e.c.PluginOptionsSet(ctx, sid, "optp", "", map[string]*string{"level": str("x")}); err == nil || !strings.Contains(err.Error(), "Level: It takes a number between 1 and 9.") {
		t.Fatalf("level x: %v", err)
	}
	set, err := e.c.PluginOptionsSet(ctx, sid, "optp", "", map[string]*string{"mode": str("1"), "level": str("4")})
	if err != nil || len(set.Missing) != 0 || set.Fields[0].Value != "" || !set.Fields[0].Saved || set.Fields[1].Value != "4" {
		t.Fatalf("set %+v %v", set, err)
	}
	b, _ := os.ReadFile(userSettings)
	creds, _ := os.ReadFile(filepath.Join(home, "credentials.json"))
	if !strings.Contains(string(b), `"level": 4`) || strings.Contains(string(b), `"mode"`) || !strings.Contains(string(creds), `"optp@inline"`) {
		t.Fatalf("settings %s\ncredentials %s", b, creds)
	}
	// A sensitive value left out keeps its saved value.
	if _, err := e.c.PluginOptionsSet(ctx, sid, "optp", "", map[string]*string{"level": str("5")}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both is connected", func() bool { up, _ := servers(); return up["plugin_optp_both"] })
	if _, err := e.c.PluginOptionsGet(ctx, sid, "nope", ""); err == nil || !strings.Contains(err.Error(), `Plugin "nope" isn't installed in this project`) {
		t.Fatalf("nope: %v", err)
	}
}
