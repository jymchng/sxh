package plugineval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Claude Code 2.1.351 does not mock a plugin's MCPB servers: a run of
// such a plugin fails with its words unless --allow-real-servers
// (capture cc-2.1.351/r2-plugopts/eval-mbp.txt). The servers of
// plugin.json mcpServers and of .mcp.json are both mocked, plugin.json
// winning a name both declare, and the copy's .mcp.json is removed so
// the real servers do not start beside the mocks.
func TestPreparePluginMCPBAndMcpJSON(t *testing.T) {
	src := filepath.Join(t.TempDir(), "mbp")
	writeFile(t, filepath.Join(src, ".claude-plugin", "plugin.json"), `{"name":"mbp","mcpServers":"./srv.mcpb"}`)
	writeFile(t, filepath.Join(src, "srv.mcpb"), "zip")
	none := func(string) []string { return nil }
	cfg := func(string) (string, error) { return "cfg.json", nil }
	_, _, err := preparePlugin(src, filepath.Join(t.TempDir(), "c"), none, cfg, "sxh", false)
	want := "mocks: plugin mbp declares MCP servers through an MCPB bundle (./srv.mcpb); mocks can only shadow servers declared inline or in .mcp.json, and record mode cannot withhold a server it cannot enumerate — pass --allow-real-servers to run this plugin's real servers"
	if err == nil || err.Error() != want {
		t.Fatalf("err %v", err)
	}
	if _, _, err := preparePlugin(src, filepath.Join(t.TempDir(), "c"), none, cfg, "sxh", true); err != nil {
		t.Fatalf("--allow-real-servers: %v", err)
	}

	src = filepath.Join(t.TempDir(), "optp")
	writeFile(t, filepath.Join(src, ".claude-plugin", "plugin.json"), `{"name":"optp","mcpServers":{"both":{"command":"a"},"pj":{"command":"b"}}}`)
	writeFile(t, filepath.Join(src, ".mcp.json"), `{"mcpServers":{"both":{"command":"c"},"mj":{"command":"d"}}}`)
	mockDir := filepath.Join(t.TempDir(), "mocks")
	writeFile(t, filepath.Join(mockDir, "mj", "ping.md"), "---\ntype: fixed\n---\npong\n")
	dirs := func(server string) []string {
		if server == "mj" {
			return []string{filepath.Join(mockDir, "mj")}
		}
		return nil
	}
	dst := filepath.Join(t.TempDir(), "c")
	mocked, dropped, err := preparePlugin(src, dst, dirs, cfg, "sxh", true)
	if err != nil || strings.Join(mocked, ",") != "mj" || len(dropped) != 0 {
		t.Fatalf("%v %v %v", mocked, dropped, err)
	}
	b, _ := os.ReadFile(filepath.Join(dst, ".claude-plugin", "plugin.json"))
	var man struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if json.Unmarshal(b, &man) != nil || man.MCPServers["both"]["command"] != "a" || man.MCPServers["mj"]["command"] != "sxh" || len(man.MCPServers) != 3 {
		t.Fatalf("manifest %s", b)
	}
	if _, err := os.Stat(filepath.Join(dst, ".mcp.json")); !os.IsNotExist(err) {
		t.Fatalf(".mcp.json kept: %v", err)
	}
}
