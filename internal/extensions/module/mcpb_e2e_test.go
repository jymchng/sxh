package extmodule_test

import (
	"archive/zip"
	"bytes"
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

// mcpbArchive is an MCPB archive whose manifest runs the MCP test
// server with no args (the test binary serves when SXH_MCP_TEST_SERVER
// is set, which the manifest takes from a user_config option).
func mcpbArchive(t *testing.T, name, option string) string {
	t.Helper()
	cmd, _ := mcptest.Command()
	// Each bundle names the binary its own way: servers of one command
	// line are folded into one.
	cmd = filepath.Dir(cmd) + "/" + strings.Repeat("./", len(name)) + filepath.Base(cmd)
	manifest, _ := json.Marshal(map[string]any{
		"manifest_version": "0.2", "name": name, "version": "1.0.0", "author": map[string]any{"name": "x"},
		"server": map[string]any{"type": "binary", "entry_point": "srv", "mcp_config": map[string]any{
			"command": cmd, "env": map[string]any{mcptest.EnvVar: "${user_config.mode}"},
		}},
		"user_config": map[string]any{"mode": json.RawMessage(option)},
	})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("manifest.json")
	_, _ = w.Write(manifest)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// D349-27 (Claude Code 2.1.349/2.1.351; capture
// cc-2.1.351/r2-gaps-b/mcpb-plugin-no-args.txt): a plugin's .mcpb MCP
// server whose manifest leaves out args starts and offers its tools as
// mcp__plugin_<plugin>_<server>__<tool>; an option comes from its
// default or from settings pluginConfigs["<id>"].mcpServers["<server>"];
// a required one without a value keeps the server from starting.
func TestPluginMCPBServer(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	t.Setenv("CLAUDE_CODE_PLUGIN_MCPB_DIR", filepath.Join(root, "mcpb"))
	userSettings := filepath.Join(root, "home", "settings.json")
	t.Setenv(settings.EnvUserFile, userSettings)
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	if err := os.MkdirAll(filepath.Dir(userSettings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userSettings, []byte(`{"pluginConfigs":{"cfgp@inline":{"mcpServers":{"saved":{"mode":"1"}}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	e := fullEnv(t, map[string]string{
		"~/plugins/mbp/plugin.json":   `{"name":"mbp","mcpServers":"./srv.mcpb"}`,
		"~/plugins/mbp/srv.mcpb":      mcpbArchive(t, "bunsrv", `{"type":"string","title":"Mode","default":"1"}`),
		"~/plugins/cfgp/plugin.json":  `{"name":"cfgp","mcpServers":["./saved.mcpb"]}`,
		"~/plugins/cfgp/saved.mcpb":   mcpbArchive(t, "saved", `{"type":"string","title":"Mode","required":true}`),
		"~/plugins/needs/plugin.json": `{"name":"needs","mcpServers":"./n.dxt"}`,
		"~/plugins/needs/n.dxt":       mcpbArchive(t, "unset", `{"type":"string","title":"Mode","required":true}`),
	}, func(c *config.Config) { allowMCP(c) })
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	for _, name := range []string{"mbp", "cfgp", "needs"} {
		if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: name, Scope: "user"}); err != nil {
			t.Fatalf("enable %s: %v", name, err)
		}
	}
	var l *client.MCPServerList
	tools := map[string]string{}
	defer func() {
		if t.Failed() {
			b, _ := json.Marshal(l)
			t.Logf("mcp.list: %s", b)
		}
	}()
	waitFor(t, "the bundled servers are connected", func() bool {
		var err error
		if l, err = e.c.MCPList(ctx, sid); err != nil {
			t.Fatal(err)
		}
		for _, s := range l.Servers {
			for _, tl := range s.Tools {
				if tl.Name == "echo" {
					tools[s.Plugin] = tl.ToolName
				}
			}
		}
		return tools["mbp"] != "" && tools["cfgp"] != ""
	})
	if tools["mbp"] != "mcp__plugin_mbp_bunsrv__echo" || tools["cfgp"] != "mcp__plugin_cfgp_saved__echo" {
		t.Fatalf("tools %v", tools)
	}
	for _, s := range l.Servers {
		if s.Plugin == "needs" {
			t.Fatalf("a bundle missing a required option was started: %+v", s)
		}
	}
	found := false
	for _, p := range l.Problems {
		if strings.Contains(p.Message, `MCPB ./n.dxt requires user configuration; MCP server "unset" not started. Configure via: /plugin → Installed → needs → Configure`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("problems %+v", l.Problems)
	}
}
