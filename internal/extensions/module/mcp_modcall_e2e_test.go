package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Claude Code 2.1.353 (D353-10, D353-84): a tool its server marks
// `_meta.ui.visibility: ["app"]` is not in the model's tool list and a
// mod reaches it only with $.mcp.call's asApp; $.mcp.call returns
// `structuredContent`, `_meta` (less the engine's keys) and a long
// result whole when no hook may redact it, the model's copy otherwise.
func TestModsMCPCallWholeAndAppOnly(t *testing.T) {
	t.Parallel()
	var ext *extmodule.Module
	e := newEnv(t, envOpts{module: func(m *extmodule.Module) { ext = m }, configure: func(c *config.Config) {
		cmd, env := mcptest.Command()
		env[mcptest.AppToolsEnv] = "1"
		c.MCP.Servers = map[string]config.MCPServer{"test": {Command: cmd, Args: []string{"-test.run=^$"}, Env: env}}
		allowMCP(c)
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	var names []string
	for _, d := range reqs[len(reqs)-1].Tools {
		names = append(names, d.Name)
	}
	all := strings.Join(names, " ")
	if !strings.Contains(all, "mcp__test__structured") || strings.Contains(all, "mcp__test__app_only") {
		t.Fatalf("the model's tools: %s", all)
	}
	var caller application.ModsMCPCaller = ext

	// The app-only tool: not found without asApp, called with it.
	if _, handled, err := caller.CallSessionMCPToolWhole(ctx, sid, "test", "app_only", json.RawMessage(`{}`), false, false); !handled || err == nil || err.Error() != `no connected MCP tool "app_only" on a server named "test"` {
		t.Fatalf("app_only without asApp: handled=%v err=%v", handled, err)
	}
	out, handled, err := caller.CallSessionMCPToolWhole(ctx, sid, "test", "app_only", json.RawMessage(`{}`), true, false)
	if err != nil || !handled || mustJSON(out) != `{"content":[{"text":"for the app","type":"text"}],"isError":false}` {
		t.Fatalf("app_only with asApp: %s handled=%v err=%v", mustJSON(out), handled, err)
	}

	if !ext.SessionMCPToolAppOnly(ctx, sid, "mcp__test__app_only") || ext.SessionMCPToolAppOnly(ctx, sid, "mcp__test__structured") {
		t.Fatal("SessionMCPToolAppOnly: app_only is the app's, structured is not")
	}

	// No hook: the result whole.
	out, handled, err = caller.CallSessionMCPToolWhole(ctx, sid, "test", "structured", json.RawMessage(`{}`), false, false)
	if err != nil || !handled {
		t.Fatalf("structured: handled=%v err=%v", handled, err)
	}
	sc, _ := out["structuredContent"].(map[string]any)
	if long, _ := sc["long"].(string); len(long) != 120000 || sc["n"] != float64(1) {
		t.Fatalf("structuredContent: n=%v long=%d", sc["n"], len(long))
	}
	if mustJSON(out["_meta"]) != `{"acme/trace":"t1"}` {
		t.Fatalf("_meta: %s", mustJSON(out["_meta"]))
	}
	if mustJSON(out["serverContent"]) != `[{"text":"see the structured result","type":"text"}]` {
		t.Fatalf("serverContent: %s", mustJSON(out["serverContent"]))
	}
	content, _ := out["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content: %d blocks", len(content))
	}
	if text, _ := content[0].(map[string]any)["text"].(string); len(text) < 120000 || !strings.HasPrefix(text, `{`) {
		t.Fatalf("content's last block is not the structured result's JSON whole (%d bytes)", len(text))
	}

	// A hook may redact it: the model's copy, no optional field, the
	// long text not whole.
	out, _, err = caller.CallSessionMCPToolWhole(ctx, sid, "test", "structured", json.RawMessage(`{}`), false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out["isError"] != false {
		t.Fatalf("hooked result has optional fields: %v", keysOf(out))
	}
	content, _ = out["content"].([]any)
	if text, _ := content[0].(map[string]any)["text"].(string); len(text) >= 120000 {
		t.Fatalf("hooked result is whole (%d bytes)", len(text))
	}

	// A tool the session does not have is left to the caller.
	if _, handled, err := caller.CallSessionMCPToolWhole(ctx, sid, "test", "nope", nil, true, false); handled || err != nil {
		t.Fatalf("unknown tool: handled=%v err=%v", handled, err)
	}
}

func keysOf(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
