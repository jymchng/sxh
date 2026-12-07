package extmodule

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/settings"
)

// disableLocalMcpServers in the managed settings keeps a stdio server
// only when the managed allowedMcpServers admits it; remote servers and
// managed-mcp.json entries without ${VAR} are not affected; a user
// settings file has no effect (CONF-91).
func TestDisableLocalMcpServers(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "managed-settings.json")
	user := filepath.Join(dir, "settings.json")
	write := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gate := func() func(mcp.Resolved) bool {
		st := settings.NewStore(settings.Paths{User: user, Managed: managed}, nil, dir)
		return localMCPGate(st.Snapshot(dir, true))
	}
	stdio := func(name, scope string, env bool, cmd ...string) mcp.Resolved {
		return mcp.Resolved{ServerConfig: mcp.ServerConfig{Name: name, Scope: scope, ExpandedFromEnv: env,
			MCPServer: config.MCPServer{Command: cmd[0], Args: cmd[1:]}}}
	}
	write(user, `{"disableLocalMcpServers": true}`)
	if gate() != nil {
		t.Fatal("a user settings file turned disableLocalMcpServers on")
	}
	write(managed, `{"disableLocalMcpServers": true, "allowedMcpServers": [{"serverCommand": ["corp-tool", "--serve"]}]}`)
	g := gate()
	if g == nil {
		t.Fatal("managed disableLocalMcpServers is off")
	}
	remote := mcp.Resolved{ServerConfig: mcp.ServerConfig{Name: "web", Scope: mcp.ScopeUser, MCPServer: config.MCPServer{Type: "http", URL: "https://mcp.example.com/"}}}
	for _, c := range []struct {
		s    mcp.Resolved
		want bool
	}{
		{stdio("corp", mcp.ScopeUser, false, "corp-tool", "--serve"), true},
		{stdio("other", mcp.ScopeProject, false, "npx", "server"), false},
		{stdio("ent", mcp.ScopeEnterprise, false, "npx", "server"), true},
		{stdio("ent-var", mcp.ScopeEnterprise, true, "npx", "server"), false},
		{remote, true},
	} {
		if got := g(c.s); got != c.want {
			t.Errorf("%s (%s): kept %v, want %v", c.s.Name, c.s.Scope, got, c.want)
		}
	}
	// No managed allow list admits no stdio server.
	write(managed, `{"disableLocalMcpServers": true}`)
	if gate()(stdio("corp", mcp.ScopeUser, false, "corp-tool", "--serve")) {
		t.Fatal("a stdio server ran without a managed allow list")
	}
}
