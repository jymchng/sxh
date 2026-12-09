package extmodule_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestPluginUsageCountsEveryKind: as Claude Code, a plugin's use is
// counted (pluginUsage, plugin.list usage_count) whenever one of its
// commands, agents, hooks or MCP tools runs, not only its skills
// (market_e2e_test.go covers the skills). One plugin per kind, so each
// count is the kind's alone.
func TestPluginUsageCountsEveryKind(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	e := fullEnv(t, map[string]string{
		"~/plugins/cmdp/plugin.json":        `{"name":"cmdp"}`,
		"~/plugins/cmdp/commands/greet.md":  "---\ndescription: Greet\n---\nGREET $ARGUMENTS\n",
		"~/plugins/agentp/plugin.json":      `{"name":"agentp"}`,
		"~/plugins/agentp/agents/helper.md": "---\nname: helper\ndescription: Helps\n---\nYou help.\n",
		"~/plugins/hookp/plugin.json":       `{"name":"hookp"}`,
		"~/plugins/hookp/hooks/hooks.json":  `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"true"}]}]}}`,
		"~/plugins/mcpp/plugin.json":        `{"name":"mcpp"}`,
		"~/plugins/mcpp/.mcp.json":          mustJSON(map[string]any{"mcpServers": map[string]any{"db": mcpServerJSON()}}),
		"~/plugins/idle/plugin.json":        `{"name":"idle"}`,
		"~/plugins/idle/commands/unused.md": "unused\n",
		"~/plugins/idle/hooks/hooks.json":   `{"hooks":{"PreToolUse":[{"matcher":"Write","hooks":[{"type":"command","command":"true"}]}]}}`,
	}, func(c *config.Config) { allowMCP(c) })
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	// Driven as by -p: a subagent runs in the foreground.
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cmdp", "agentp", "hookp", "mcpp", "idle"} {
		if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: name, Scope: "user"}); err != nil {
			t.Fatalf("enable %s: %v", name, err)
		}
	}
	counts := func() map[string]int {
		var res struct {
			Plugins []struct {
				Name       string
				UsageCount int `json:"usage_count"`
			}
		}
		if err := e.c.Do(ctx, "plugin.list", map[string]any{"session_id": sid}, &res); err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, p := range res.Plugins {
			out[p.Name] = p.UsageCount
		}
		return out
	}
	expect := func(what string, want map[string]int) {
		t.Helper()
		waitFor(t, what, func() bool {
			got := counts()
			for k, v := range want {
				if got[k] != v {
					return false
				}
			}
			return true
		})
	}
	expect("nothing counted yet", map[string]int{"cmdp": 0, "agentp": 0, "hookp": 0, "mcpp": 0, "idle": 0})

	// A command: the user runs /cmdp:greet.
	var r struct{ Prompt string }
	if err := e.c.Do(ctx, "commands.render", map[string]any{"session_id": sid, "name": "cmdp:greet", "arguments": "you", "invocation": true}, &r); err != nil || r.Prompt == "" {
		t.Fatalf("commands.render = %+v, %v", r, err)
	}
	expect("the command counts", map[string]int{"cmdp": 1})

	// A hook: hookp's PreToolUse hook runs on a Read call (idle's, on
	// Write, does not).
	readArgs, _ := json.Marshal(map[string]any{"file_path": filepath.Join(e.ws, "nope.txt")})
	var mcpTool string
	var list struct {
		Servers []struct {
			Name, Plugin string
			Tools        []struct {
				Name     string
				ToolName string `json:"tool_name"`
			}
		}
	}
	taskArgs, _ := json.Marshal(map[string]any{"description": "help", "prompt": "CHILD help", "subagent_type": "agentp:helper", "run_in_background": false})
	script := func() {
		rules := []fake.Rule{
			{Name: "read", Match: "^read it$", Steps: []fake.ScriptStep{
				{ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: readArgs}}},
				{Text: []string{"read done"}},
			}},
			{Name: "agent", Match: "^use the helper$", Steps: []fake.ScriptStep{
				{ToolCalls: []fake.ToolCall{{ID: "a1", Name: "Agent", Args: taskArgs}}},
				{Text: []string{"agent done"}},
			}},
			{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{{Text: []string{"HELPED"}}}},
		}
		if mcpTool != "" {
			rules = append(rules, fake.Rule{Name: "mcp", Match: "^call the db$", Steps: []fake.ScriptStep{
				{ToolCalls: []fake.ToolCall{{ID: "m1", Name: mcpTool, Args: json.RawMessage(`{"text":"hi"}`)}}},
				{Text: []string{"mcp done"}},
			}})
		}
		e.d.Fake().SetScript(&fake.Script{Rules: rules})
	}
	script()
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("read turn = %+v", tr)
	}
	expect("the hook counts", map[string]int{"hookp": 1, "cmdp": 1, "idle": 0})

	// An agent: the model starts agentp:helper.
	if tr := e.run(e.c, sid, "use the helper"); tr.Status != "COMPLETED" {
		t.Fatalf("agent turn = %+v", tr)
	}
	expect("the agent counts", map[string]int{"agentp": 1, "hookp": 1})

	// An MCP tool of the plugin's server.
	waitFor(t, "the plugin's server is connected", func() bool {
		if err := e.c.Do(ctx, "mcp.list", map[string]any{"session_id": sid}, &list); err != nil {
			t.Fatal(err)
		}
		for _, s := range list.Servers {
			for _, tl := range s.Tools {
				if s.Plugin == "mcpp" && tl.Name == "echo" {
					mcpTool = tl.ToolName
				}
			}
		}
		return mcpTool != ""
	})
	script()
	if tr := e.run(e.c, sid, "call the db"); tr.Status != "COMPLETED" {
		t.Fatalf("mcp turn = %+v", tr)
	}
	expect("the MCP tool counts", map[string]int{"mcpp": 1, "agentp": 1, "hookp": 1, "cmdp": 1, "idle": 0})
}
