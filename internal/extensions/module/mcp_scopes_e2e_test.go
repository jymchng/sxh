package extmodule_test

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

func serverNames(l *client.MCPServerList) string {
	var out []string
	for _, s := range l.Servers {
		out = append(out, s.Name+":"+s.Scope)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func problemsText(l *client.MCPServerList) string {
	b, _ := json.Marshal(l.Problems)
	return string(b)
}

// TestMCPScopesFromGlobalFile (CONF-100, CONF-102, CONF-114): user and
// local servers come from ~/.sxh.json at every load (no restart); local
// beats user for the same name; the session keys mcp_config and
// strict_mcp_config add the dynamic scope and keep only it; an invalid
// document is refused; managed-mcp.json has exclusive control and
// ignores --mcp-config with a problem.
func TestMCPScopesFromGlobalFile(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: allowMCP})
	srv := mcpServerJSON()
	e.write("~/.sxh.json", mustJSON(map[string]any{
		"mcpServers": map[string]any{"both": srv, "u": srv},
		"projects":   map[string]any{e.ws: map[string]any{"mcpServers": map[string]any{"both": srv, "l": srv}}},
	}))
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	list, err := e.c.MCPList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if got := serverNames(list); got != "both:local,l:local,u:user" {
		t.Fatalf("servers = %s (%s)", got, problemsText(list))
	}
	if !strings.Contains(problemsText(list), "is replaced by a server of the same name in a stronger scope") {
		t.Fatalf("shadowed problem missing: %s", problemsText(list))
	}

	// The dynamic scope of the session.
	dyn := mustJSON(map[string]any{"mcpServers": map[string]any{"d": srv}})
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "mcp_config": dyn}, nil); err != nil {
		t.Fatal(err)
	}
	list, _ = e.c.MCPList(ctx, sid)
	if got := serverNames(list); got != "both:local,d:dynamic,l:local,u:user" {
		t.Fatalf("with mcp_config = %s", got)
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "strict_mcp_config": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	list, _ = e.c.MCPList(ctx, sid)
	if got := serverNames(list); got != "d:dynamic" {
		t.Fatalf("strict = %s", got)
	}
	for _, bad := range []map[string]any{
		{"session_id": sid, "mcp_config": "{"},
		{"session_id": sid, "strict_mcp_config": "yes"},
	} {
		if err := e.c.Do(ctx, "session.configure", bad, nil); rpcCode(err) != -32602 {
			t.Fatalf("%v: %v", bad, err)
		}
	}

	// Giving a session MCP servers needs the approver role: a controller
	// is denied with the protocol's denied code (-32004; it was -32003,
	// the timeout code).
	ctlSid := e.session(e.c, "controller")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": ctlSid, "mcp_config": dyn}, nil); rpcCode(err) != -32004 {
		t.Fatalf("mcp_config by a controller: %v", err)
	}

	// managed-mcp.json: exclusive control.
	e.write("~/managed/managed-mcp.json", mustJSON(map[string]any{"mcpServers": map[string]any{"corp": srv}}))
	// The file watcher picks it up without a restart.
	waitFor(t, "enterprise servers only", func() bool {
		list, _ = e.c.MCPList(ctx, sid)
		return serverNames(list) == "corp:enterprise"
	})
	if !strings.Contains(problemsText(list), "has exclusive control over MCP servers") {
		t.Fatalf("enterprise problem missing: %s", problemsText(list))
	}
}

// TestMCPHeadersHelperNeedsTrust (CONF-113): the headersHelper of a
// local server is not run in a workspace without persisted trust; the
// server fails with Claude Code's reason.
func TestMCPHeadersHelperNeedsTrust(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: allowMCP})
	e.write("~/.sxh.json", mustJSON(map[string]any{
		"projects": map[string]any{e.ws: map[string]any{"mcpServers": map[string]any{
			"h": map[string]any{"type": "http", "url": "http://127.0.0.1:9/mcp", "headersHelper": "echo {}"}}}},
	}))
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	list, err := e.c.MCPList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(problemsText(list), "headersHelper not run: this workspace has no persisted trust") {
		t.Fatalf("problems = %s", problemsText(list))
	}
	waitFor(t, "h failed", func() bool {
		l, _ := e.c.MCPList(ctx, sid)
		return len(l.Servers) == 1 && strings.Contains(l.Servers[0].Error, "headersHelper not run")
	})
}

// TestMCPResetProjectChoices (CONF-109): mcp.reset_project_choices
// forgets the approvals of the project's .mcp.json servers.
func TestMCPResetProjectChoices(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, configure: allowMCP, files: map[string]string{
		".mcp.json": mustJSON(map[string]any{"mcpServers": map[string]any{"proj": mcpServerJSON()}}),
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if _, err := e.c.MCPApprove(ctx, sid, "proj", true, false); err != nil {
		t.Fatal(err)
	}
	list, _ := e.c.MCPList(ctx, sid)
	if list.Servers[0].Approval == "pending" {
		t.Fatalf("approved = %+v", list.Servers[0])
	}
	if err := e.c.Do(ctx, "mcp.reset_project_choices", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	list, _ = e.c.MCPList(ctx, sid)
	if list.Servers[0].Approval != "pending" {
		t.Fatalf("after reset = %+v", list.Servers[0])
	}
}

// TestMCPNonInteractiveSession (CONF-115): a non-interactive session
// ("sxh -p", mcp_non_interactive) behaves as Claude Code's print mode:
// the project's .mcp.json is read in an untrusted folder, pending
// servers are used without asking, rejected ones stay rejected
// (setting_sources: TestMCPSelectionAutoApproval).
func TestMCPNonInteractiveSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: allowMCP, files: map[string]string{
		".mcp.json": mustJSON(map[string]any{"mcpServers": map[string]any{"proj": mcpServerJSON(), "no": mcpServerJSON()}}),
	}})
	// The rejection, as an older version stored it in ~/.sxh.json (the
	// test daemon runs no settings module).
	e.write("~/.sxh.json", mustJSON(map[string]any{"projects": map[string]any{e.ws: map[string]any{"disabledMcpjsonServers": []string{"no"}}}}))
	ctx := context.Background()
	state := func(sid string) string {
		l, err := e.c.MCPList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range l.Servers {
			out = append(out, s.Name+":"+s.Approval)
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	sid := e.session(e.c, "admin")
	if got := state(sid); got != "" {
		t.Fatalf("interactive session in an untrusted folder: %s", got)
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "mcp_non_interactive": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := state(sid); got != "no:denied,proj:approved" {
		t.Fatalf("non-interactive: %s", got)
	}
}

// TestNonInteractiveSessionTrustsFolder (PROMPT-24): as Claude Code
// 2.1.337's print mode (Sg), a non-interactive session ("sxh -p") reads
// an untrusted folder as trusted, so its project commands, skills and
// hooks load (--ignore-persisted-trust: TestRunTrustIgnoresPersisted).
func TestNonInteractiveSessionTrustsFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: allowMCP, files: map[string]string{
		".sxh/commands/proj.md":       "project command\n",
		".sxh/skills/pskill/SKILL.md": "---\ndescription: a project skill\n---\nbody\n",
		".sxh/settings.json":          mustJSON(map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{"matcher": "Read", "hooks": []any{map[string]any{"type": "command", "command": "true"}}}}}}),
		".mcp.json":                   mustJSON(map[string]any{"mcpServers": map[string]any{"proj": mcpServerJSON()}}),
	}})
	ctx := context.Background()
	state := func(sid string) string {
		cmds, err := ownCommands(e.c.CommandsList(ctx, sid))
		if err != nil {
			t.Fatal(err)
		}
		skills, err := e.c.SkillsList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		hl, err := e.c.HooksList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		ml, err := e.c.MCPList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		if _, ok := commandMap(cmds)["proj"]; ok {
			out = append(out, "command")
		}
		for _, s := range skills.Skills {
			if s.Name == "pskill" {
				out = append(out, "skill")
			}
		}
		for _, h := range hl.Hooks {
			if h.Scope == "project" {
				out = append(out, "hook")
			}
		}
		for _, s := range ml.Servers {
			out = append(out, "mcp:"+s.Approval)
		}
		return strings.Join(out, ",")
	}
	sid := e.session(e.c, "admin")
	if got := state(sid); got != "" {
		t.Fatalf("interactive session in an untrusted folder: %s", got)
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "mcp_non_interactive": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := state(sid); got != "command,skill,hook,mcp:approved" {
		t.Fatalf("non-interactive: %s", got)
	}
}
