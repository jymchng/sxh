package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/pkg/client"
)

func modernServerConfig(mode string) config.MCPServer {
	cmd, _ := mcptest.Command()
	return config.MCPServer{Command: cmd, Args: []string{"-test.run=^$"}, Env: map[string]string{mcptest.EnvVar: "1," + mode}}
}

// A skill served by a revision 2026-07-28 MCP server is listed as
// "<server>:<skill>" and loaded from the server through the Skill tool;
// its shell expansion does not run. OWN-045: the call asks for this
// version of the skill (about.mcp_skill), "Allow this version" saves
// Skill(<name>@<version>) to the user settings, and the next call is
// allowed by that rule without a prompt.
func TestMCPServedSkillLoads(t *testing.T) {
	// Not parallel: the user settings file the approval writes to is set
	// through the environment.
	userFile := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv(settings.EnvUserFile, userFile)
	e := fullEnv(t, nil, func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"sk": modernServerConfig("modern,skills")}
		c.MCP.Blocking = true
		allowMCP(c)
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	// A first turn connects the server (MCP.Blocking); its skills are
	// listed once it is connected (slow on a loaded machine).
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if got := e.run(e.c, sid, "hello"); got.Status != "COMPLETED" {
		t.Fatalf("first turn = %+v", got)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "s1", Tool: "Skill", Args: json.RawMessage(`{"skill":"sk:greet-user","args":"Ada"}`)},
		fake.TextStep{Chunks: []string{"done"}},
		fake.ToolCallStep{CallID: "s2", Tool: "Skill", Args: json.RawMessage(`{"skill":"sk:greet-user","args":"Bob"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	waitFor(t, "the MCP skill in the listing", func() bool {
		l, err := e.c.SkillsList(ctx, sid)
		if err != nil {
			return false
		}
		for _, sk := range l.Skills {
			if sk.Name == "sk:greet-user" {
				return true
			}
		}
		return false
	})
	tr, err := e.c.TurnSubmitWith(ctx, sid, "greet", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ap := pendingApproval(t, e, sid)
	if ap.Tool != "Skill" || ap.About == nil || ap.About.MCPSkill == nil {
		t.Fatalf("approval = %+v", ap)
	}
	ms := ap.About.MCPSkill
	if ms.Name != "sk:greet-user" || ms.Server != "sk" || !strings.HasPrefix(ms.Version, "sha256:") || len(ms.Version) != 71 || ms.Files < 1 {
		t.Fatalf("mcp_skill = %+v", ms)
	}
	wantReason := `Load skill "sk:greet-user". It can direct sxh to run code. Its provider can change it at any time. Version ` + ms.Version[:15] + `…, from the MCP server "sk".`
	if ap.Reason != wantReason {
		t.Fatalf("reason = %q", ap.Reason)
	}
	var user *client.GrantOption
	for i := range ap.GrantOptions {
		if ap.GrantOptions[i].Scope == client.ScopeUser {
			user = &ap.GrantOptions[i]
		}
	}
	if user == nil || user.Label != "Allow this version of sk:greet-user (saved in your user settings)" {
		t.Fatalf("grant options = %+v", ap.GrantOptions)
	}
	if _, err := e.c.PermissionApprove(ctx, ap.ID, client.ApproveOptions{Scope: client.ScopeUser}); err != nil {
		t.Fatal(err)
	}
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", got)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d", len(reqs))
	}
	reqs = reqs[1:]
	if sys := modelContext(reqs[0]); !strings.Contains(sys, "- sk:greet-user: Greet the user warmly.") {
		t.Fatalf("skill index = %s", sys)
	}
	txt := reqText(reqs[1])
	if !strings.Contains(txt, "Greet Ada warmly.") || strings.Contains(txt, "SHOULD-NOT-RUN\\n") || strings.Contains(txt, "was not loaded") {
		t.Fatalf("skill body = %s", txt)
	}
	rules, err := e.c.PermissionRules(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	saved := false
	for _, r := range rules.Rules {
		if r.Rule == "Skill(sk:greet-user@"+ms.Version+")" && r.Scope == "user" {
			saved = true
		}
	}
	if !saved {
		t.Fatalf("the version rule is not in the user settings: %+v", rules.Rules)
	}
	if b, _ := os.ReadFile(userFile); !strings.Contains(string(b), "Skill(sk:greet-user@"+ms.Version+")") {
		t.Fatalf("user settings file = %s", b)
	}
	// The saved rule allows this version: no prompt.
	if got := e.run(e.c, sid, "again"); got.Status != "COMPLETED" {
		t.Fatalf("second turn = %+v", got)
	}
	if txt := reqText(e.d.Fake().Requests()[4]); !strings.Contains(txt, "Greet Bob warmly.") {
		t.Fatalf("second skill body = %s", txt)
	}
}

// A server still connecting when the turn starts is not waited for:
// WaitForMcpServers is offered and reports it once it connects.
func TestWaitForMcpServers(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"late": modernServerConfig("slowstart")}
		c.MCP.ConnectWait = config.Duration(50 * time.Millisecond)
		// Offered only when tool search is off (Claude Code 2.1.346).
		c.MCP.ToolSearch = "false"
		allowMCP(c)
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "w1", Tool: "WaitForMcpServers", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "use late"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if names := toolNames(reqs[0]); !contains(names, "WaitForMcpServers") || contains(names, "mcp__late__echo") {
		t.Fatalf("first tools = %v", names)
	}
	if txt := reqText(reqs[1]); !strings.Contains(txt, "ready: true") || !strings.Contains(txt, "Connected (their tools are now available — call them directly): late") {
		t.Fatalf("wait result = %s", txt)
	}
}

// TestWaitForMcpServersNotOfferedWithToolSearch (08-mcp, probed on
// Claude Code 2.1.346): with tool search on, a server still connecting
// does not bring WaitForMcpServers into the tools.
func TestWaitForMcpServersNotOfferedWithToolSearch(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"late": modernServerConfig("slowstart")}
		c.MCP.ConnectWait = config.Duration(50 * time.Millisecond)
		c.MCP.ToolSearch = "true"
		allowMCP(c)
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"done"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if names := toolNames(e.d.Fake().Requests()[0]); contains(names, "WaitForMcpServers") {
		t.Fatalf("tools = %v", names)
	}
}

// A print-mode session (mcp_non_interactive) waits for each of its
// --mcp-config servers until it has connected or failed, as Claude Code
// 2.1.346 does (probed). The servers of the configuration files get the
// bounded wait only: one that has not answered is not in the first
// request, and the turn runs (2.1.358, live, capture
// cc-2.1.358/extensions-runtime, cases in3 and in4).
func TestPrintModeWaitsForServers(t *testing.T) {
	t.Parallel()
	for _, dynamic := range []bool{true, false} {
		e := newEnv(t, envOpts{configure: func(c *config.Config) {
			if !dynamic {
				c.MCP.Servers = map[string]config.MCPServer{"late": modernServerConfig("slowstart")}
			}
			c.MCP.ConnectWait = config.Duration(50 * time.Millisecond)
			allowMCP(c)
		}})
		sid := e.session(e.c, "admin")
		conf := map[string]any{"session_id": sid, "mcp_non_interactive": "true"}
		if dynamic {
			sv := modernServerConfig("slowstart")
			doc, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"late": map[string]any{"command": sv.Command, "args": sv.Args, "env": sv.Env}}})
			if err != nil {
				t.Fatal(err)
			}
			conf["mcp_config"] = string(doc)
		}
		if err := e.c.Do(context.Background(), "session.configure", conf, nil); err != nil {
			t.Fatal(err)
		}
		e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"done"}})
		if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", tr)
		}
		names := toolNames(e.d.Fake().Requests()[0])
		if got := contains(names, "mcp__late__echo"); got != dynamic {
			t.Fatalf("dynamic %v: first tools = %v", dynamic, names)
		}
	}
}

// OWN-045 (Claude Code `Zgc`): a deny rule on the Skill tool or on the
// skill's MCP server also stops a line the user types for an MCP skill;
// without one the line renders.
func TestMCPSkillTypedLineDenied(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ rule, want string }{
		{"", ""},
		{"Skill", `The skill "/sk:greet-user" was not loaded, because a deny rule for the Skill tool applies to it. For a skill from an MCP server, a deny rule also stops a line that the owner of the session types.`},
		{"mcp__sk", `The skill "/sk:greet-user" was not loaded, because a deny rule for its MCP server applies to it. For a skill from an MCP server, a deny rule also stops a line that the owner of the session types.`},
	} {
		e := newEnv(t, envOpts{configure: func(c *config.Config) {
			c.MCP.Servers = map[string]config.MCPServer{"sk": modernServerConfig("modern,skills")}
			c.MCP.Blocking = true
			if tc.rule != "" {
				c.Permissions.Rules = append(c.Permissions.Rules, config.RuleConfig{Tools: []string{tc.rule}, Effect: "deny"})
			}
		}})
		sid := e.session(e.c, "admin")
		// A turn connects the servers (MCP.Blocking).
		e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
		if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", tr)
		}
		var r struct {
			Prompt string `json:"prompt"`
		}
		var err error
		waitFor(t, "the MCP skill", func() bool {
			err = e.c.Do(context.Background(), "commands.render", map[string]any{"session_id": sid, "name": "sk:greet-user", "arguments": "Ada", "invocation": true}, &r)
			return err == nil || !strings.Contains(err.Error(), "not found")
		})
		if tc.want == "" {
			if err != nil || !strings.Contains(r.Prompt, "Greet Ada warmly.") {
				t.Fatalf("no rule: %v %q", err, r.Prompt)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("rule %s: %v", tc.rule, err)
		}
	}
}
