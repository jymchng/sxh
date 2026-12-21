package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestReloadRestartsFailedPluginServer: /reload-plugins
// (extensions.reload) starts a plugin's local MCP server that had
// failed to start again at once, not at its next backoff (Claude Code
// 2.1.352, D352-44).
func TestReloadRestartsFailedPluginServer(t *testing.T) {
	flag := filepath.Join(t.TempDir(), "ready")
	cmd, env := mcptest.Command()
	// The server fails to start until the flag file exists.
	srv, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"srv": map[string]any{
		"command": "sh", "args": []string{"-c", `test -f "$1" || exit 3; shift; exec "$@"`, "sh", flag, cmd, "-test.run=^$"}, "env": env,
	}}})
	e := fullEnv(t, map[string]string{
		"~/plugins/flaky/plugin.json": `{"name":"flaky"}`,
		"~/plugins/flaky/.mcp.json":   string(srv),
	}, func(c *config.Config) { allowMCP(c) })
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "flaky", Scope: "user"}); err != nil {
		t.Fatal(err)
	}
	state := func() (status string, restarts int) {
		t.Helper()
		l, err := e.c.MCPList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range l.Servers {
			if s.Plugin == "flaky" {
				return string(s.Status), s.Restarts
			}
		}
		return "", 0
	}
	// After the second automatic retry the next one is seconds away.
	waitFor(t, "the server has failed three times", func() bool {
		status, restarts := state()
		return status == "failed" && restarts >= 2
	})
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx, "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2500 * time.Millisecond)
	for {
		if status, _ := state(); status == "connected" {
			break
		}
		if time.Now().After(deadline) {
			status, restarts := state()
			t.Fatalf("the failed server was not started again by the reload: %s after %d restarts", status, restarts)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
