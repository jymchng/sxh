package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// allowMCP adds an explicit allow rule for MCP tools so the tests do
// not depend on the permission policy's default for network tools.
func allowMCP(c *config.Config) {
	c.Permissions.Rules = append([]config.RuleConfig{{Tools: []string{"mcp__*"}, Effect: "allow"}}, c.Permissions.Rules...)
}

// TestMCPToolThroughAgentLoop: a user-scope stdio server's tool is
// offered to the model as mcp__test__echo and a model tool call runs on
// the server; the model sees the server's result.
func TestMCPToolThroughAgentLoop(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"test": mcpServerConfig()}
		allowMCP(c)
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__echo", Args: json.RawMessage(`{"text":"hi there"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.run(e.c, sid, "call echo")
	if tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if !contains(toolNames(reqs[0]), "mcp__test__echo") {
		t.Fatalf("mcp__test__echo not offered: %v", toolNames(reqs[0]))
	}
	if !strings.Contains(reqText(reqs[1]), "echo: hi there") {
		t.Fatalf("model did not see the MCP result: %s", reqText(reqs[1]))
	}

	list, err := e.c.MCPList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Servers) != 1 {
		t.Fatalf("servers = %+v", list.Servers)
	}
	s := list.Servers[0]
	if s.Name != "test" || s.Scope != "user" || s.Status != "connected" || s.Approval != "not_required" || !s.Enabled || s.Transport != "stdio" {
		t.Fatalf("server = %+v", s)
	}
	var echo *client.MCPTool
	for i := range s.Tools {
		if s.Tools[i].Name == "echo" {
			echo = &s.Tools[i]
		}
	}
	if echo == nil || echo.ToolName != "mcp__test__echo" {
		t.Fatalf("tools = %+v", s.Tools)
	}

	// Restart reconnects now and counts the restart.
	st, err := e.c.MCPRestart(ctx, sid, "test")
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "connected" || st.Restarts < 1 {
		t.Fatalf("after restart: %+v", st)
	}
	if _, err := e.c.MCPRestart(ctx, sid, "nope"); rpcCode(err) != -32001 {
		t.Fatalf("restart unknown server: %v", err)
	}
}

// TestMCPPromptsAndResources: prompts are commands named
// mcp__<server>__<prompt> (the same name everywhere) and resources are
// listed with their @server:uri mention and readable.
func TestMCPPromptsAndResources(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"test": mcpServerConfig()}
	}})
	ctx := context.Background()
	sid := e.session(e.c, "controller")

	// A controller's list starts idle servers in the background.
	var cmd *client.CommandInfo
	waitFor(t, "MCP prompt in commands.list", func() bool {
		list, err := ownCommands(e.c.CommandsList(ctx, sid))
		if err != nil {
			t.Fatal(err)
		}
		for i := range list.Commands {
			if list.Commands[i].Kind == "mcp_prompt" {
				cmd = &list.Commands[i]
				return true
			}
		}
		return false
	})
	if cmd.Name != "mcp__test__greet" || cmd.Server != "test" || cmd.Scope != "mcp" || cmd.Source != "mcp:test" ||
		len(cmd.Arguments) != 1 || cmd.Arguments[0].Name != "who" || cmd.ArgumentHint == "" {
		t.Fatalf("prompt command = %+v", cmd)
	}
	r, err := e.c.CommandsRender(ctx, sid, "/mcp__test__greet", "World")
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "mcp_prompt" || r.Name != "mcp__test__greet" || !strings.Contains(r.Prompt, "Say hello to World.") {
		t.Fatalf("render = %+v", r)
	}

	res, err := e.c.MCPResources(ctx, sid, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Resources) != 1 || res.Resources[0].URI != "test://hello" || res.Resources[0].Mention != "@test:test://hello" {
		t.Fatalf("resources = %+v", res.Resources)
	}
	server, uri, ok := client.ParseMCPMention(res.Resources[0].Mention)
	if !ok || server != "test" || uri != "test://hello" {
		t.Fatalf("ParseMCPMention = %q %q %v", server, uri, ok)
	}
	read, err := e.c.MCPReadResource(ctx, sid, server, uri)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Contents) != 1 || !strings.Contains(read.Contents[0].Text, "hello from the test server") {
		t.Fatalf("read = %+v", read)
	}
	if _, err := e.c.MCPReadResource(ctx, sid, "test", "test://missing"); rpcCode(err) != -32001 {
		t.Fatalf("missing resource: %v", err)
	}

	// COMP-18: "@server:uri" in a prompt attaches the resource, in
	// Claude Code 2.1.339's words, in a system message after the prompt;
	// a uri the server does not list attaches nothing.
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
	tr, err := e.c.TurnSubmitWith(ctx, sid, "what does @test:test://hello say?", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", got)
	}
	reqs := e.d.Fake().Requests()
	msgs := reqs[len(reqs)-1].Messages
	blocks := userBlocks(t, reqs[len(reqs)-1])
	if len(blocks) != 1 || blocks[0] != "what does @test:test://hello say?" {
		t.Fatalf("the prompt message: %q", blocks)
	}
	var note string
	for i := len(msgs) - 1; i >= 0 && msgs[i].Role != providers.RoleUser; i-- {
		for _, b := range msgs[i].Blocks {
			if tb, ok := b.(providers.TextBlock); ok && msgs[i].Role == providers.RoleSystem && strings.HasPrefix(tb.Text, "Full contents of resource:") {
				note = tb.Text
			}
		}
	}
	if !strings.HasPrefix(note, "Full contents of resource:\n") || !strings.Contains(note, "hello from the test server") ||
		!strings.HasSuffix(note, "\n\nDo NOT read this resource again unless you think it may have changed, since you already have the full contents.") {
		t.Fatalf("the resource note: %q", note)
	}

	// An observer can read but not render or read resources.
	obs := e.d.Client(t)
	if _, err := obs.SessionAttach(ctx, sid, "observer"); err != nil {
		t.Fatal(err)
	}
	if _, err := obs.MCPList(ctx, sid); err != nil {
		t.Fatalf("observer mcp.list: %v", err)
	}
	if _, err := obs.CommandsRender(ctx, sid, "mcp__test__greet", "x"); rpcCode(err) != -32004 {
		t.Fatalf("observer render: %v", err)
	}
	if _, err := obs.MCPReadResource(ctx, sid, "test", "test://hello"); rpcCode(err) != -32004 {
		t.Fatalf("observer read_resource: %v", err)
	}
}

// TestMCPProjectServerApproval: a project server (.mcp.json of a
// trusted workspace) is not started until approved; the pending state
// is a durable event; the decision is stored per workspace (and
// survives a restart); the approval names the server (an edited
// definition keeps it, as in Claude Code); an approver
// role is required.
func TestMCPProjectServerApproval(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, configure: allowMCP, files: map[string]string{
		".mcp.json": mustJSON(map[string]any{"mcpServers": map[string]any{"proj": mcpServerJSON()}}),
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	list, err := e.c.MCPList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if !list.Trusted || len(list.Servers) != 1 {
		t.Fatalf("list = %+v", list)
	}
	if s := list.Servers[0]; s.Name != "proj" || s.Scope != "project" || s.Status != "pending_approval" || s.Approval != "pending" {
		t.Fatalf("pending server = %+v", s)
	}
	req := e.events(sid, "mcp.server_approval_required")
	if len(req) != 1 || req[0]["server"] != "proj" || req[0]["transport"] != "stdio" || req[0]["fingerprint"] == "" {
		t.Fatalf("approval_required events = %v", req)
	}

	// Pending: no tools offered to the model.
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "hello")
	for _, n := range toolNames(e.d.Fake().Requests()[0]) {
		if strings.HasPrefix(n, "mcp__proj__") {
			t.Fatalf("pending server offered tool %s", n)
		}
	}
	// Still one announcement per session and definition.
	if n := len(e.events(sid, "mcp.server_approval_required")); n != 1 {
		t.Fatalf("approval_required announced %d times", n)
	}

	// A controller may not decide.
	ctl := e.d.Client(t)
	if _, err := ctl.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl.MCPApprove(ctx, sid, "proj", true, false); rpcCode(err) != -32004 {
		t.Fatalf("controller approve: %v", err)
	}
	if _, err := ctl.MCPSetEnabled(ctx, sid, "proj", false); rpcCode(err) != -32004 {
		t.Fatalf("controller set_enabled: %v", err)
	}
	if _, err := e.c.MCPApprove(ctx, sid, "proj", false, true); rpcCode(err) != -32602 {
		t.Fatalf("deny with all: %v", err)
	}

	ap, err := e.c.MCPApprove(ctx, sid, "proj", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if !ap.Approved || ap.State.Approval != "approved" || ap.State.Status == "pending_approval" {
		t.Fatalf("approve = %+v", ap)
	}
	dec := e.events(sid, "mcp.server_approval_decided")
	if len(dec) != 1 || dec[0]["approved"] != true || dec[0]["by"] == "" {
		t.Fatalf("decided events = %v", dec)
	}

	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__proj__echo", Args: json.RawMessage(`{"text":"approved"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "use it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if reqs := e.d.Fake().Requests(); !strings.Contains(reqText(reqs[len(reqs)-1]), "echo: approved") {
		t.Fatalf("approved server not used: %s", reqText(reqs[len(reqs)-1]))
	}

	// The decision survives a restart.
	e.d.Restart(t)
	e.c = e.d.Client(t)
	if _, err := e.c.SessionAttach(ctx, sid, "admin"); err != nil {
		t.Fatal(err)
	}
	list, err = e.c.MCPList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if s := list.Servers[0]; s.Approval != "approved" || s.Status == "pending_approval" {
		t.Fatalf("after restart: %+v", s)
	}

	// The workspace switch turns it off (and survives a restart too).
	st, err := e.c.MCPSetEnabled(ctx, sid, "proj", false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "disabled" || st.Enabled {
		t.Fatalf("disabled = %+v", st)
	}
	if ev := e.events(sid, "mcp.server_state_changed"); len(ev) != 1 || ev[0]["enabled"] != false {
		t.Fatalf("state_changed events = %v", ev)
	}
	e.d.Restart(t)
	e.c = e.d.Client(t)
	if _, err := e.c.SessionAttach(ctx, sid, "admin"); err != nil {
		t.Fatal(err)
	}
	list, _ = e.c.MCPList(ctx, sid)
	if s := list.Servers[0]; s.Status != "disabled" {
		t.Fatalf("switch lost on restart: %+v", s)
	}
	if _, err := e.c.MCPSetEnabled(ctx, sid, "proj", true); err != nil {
		t.Fatal(err)
	}

	// As in Claude Code, the approval names the server: an edited
	// definition stays approved. "Continue without" denies.
	e.write(".mcp.json", mustJSON(map[string]any{"mcpServers": map[string]any{"proj": mcpServerJSON("-test.v=false")}}))
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	list, _ = e.c.MCPList(ctx, sid)
	if s := list.Servers[0]; s.Status == "pending_approval" || s.Approval != "approved" {
		t.Fatalf("changed definition: %+v", s)
	}
	ap, err = e.c.MCPApprove(ctx, sid, "proj", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if ap.State.Status != "denied" || ap.State.Approval != "denied" {
		t.Fatalf("deny = %+v", ap.State)
	}
	if _, err := e.c.MCPRestart(ctx, sid, "proj"); rpcCode(err) != -32002 {
		t.Fatalf("restart of a denied server: %v", err)
	}

	// "This and all future servers" approves a new server too.
	e.write(".mcp.json", mustJSON(map[string]any{"mcpServers": map[string]any{
		"proj": mcpServerJSON("-test.v=false"), "other": mcpServerJSON(),
	}}))
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.MCPApprove(ctx, sid, "other", true, true); err != nil {
		t.Fatal(err)
	}
	e.write(".mcp.json", mustJSON(map[string]any{"mcpServers": map[string]any{
		"proj": mcpServerJSON("-test.v=false"), "other": mcpServerJSON(), "third": mcpServerJSON(),
	}}))
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	list, _ = e.c.MCPList(ctx, sid)
	got := map[string]string{}
	for _, s := range list.Servers {
		got[s.Name] = s.Approval
	}
	if got["third"] != "approved" || got["proj"] != "denied" || got["other"] != "approved" {
		t.Fatalf("approvals = %v", got)
	}

	// User servers need no approval.
	if _, err := e.c.MCPApprove(ctx, sid, "nope", true, false); rpcCode(err) != -32001 {
		t.Fatalf("approve unknown: %v", err)
	}
}

// TestMCPResourceMentionPermissions (COMP-18): as Claude Code 2.1.339
// (checked live 2026-12-10), a typed "@server:uri" is read unless a deny
// rule names the whole ReadMcpResourceTool; an ask rule, a rule with
// content and rules on the server's tools do not stop it. Denied, the
// model gets Claude Code's note and the row says so.
func TestMCPResourceMentionPermissions(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, rules []config.RuleConfig) (string, map[string]string) {
		e := newEnv(t, envOpts{configure: func(c *config.Config) {
			c.MCP.Servers = map[string]config.MCPServer{"test": mcpServerConfig()}
			c.Permissions.Rules = append(rules, c.Permissions.Rules...)
		}})
		ctx := context.Background()
		sid := e.session(e.c, "controller")
		waitFor(t, "the resource is listed", func() bool {
			res, err := e.c.MCPResources(ctx, sid, "")
			return err == nil && len(res.Resources) == 1
		})
		e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
		tr, err := e.c.TurnSubmitWith(ctx, sid, "see @test:test://hello", client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", got)
		}
		reqs := e.d.Fake().Requests()
		msgs := reqs[len(reqs)-1].Messages
		var note string
		if m := msgs[len(msgs)-1]; m.Role == providers.RoleSystem {
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.TextBlock); ok {
					note += tb.Text
				}
			}
		}
		items, err := e.c.ConversationHistory(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		var row map[string]string
		for _, it := range items {
			var c struct {
				Mentions []map[string]string `json:"mentions"`
			}
			if it.Type == "user_message" && json.Unmarshal(it.Content, &c) == nil && len(c.Mentions) > 0 {
				row = c.Mentions[0]
			}
		}
		return note, row
	}
	t.Run("read", func(t *testing.T) {
		t.Parallel()
		note, row := run(t, []config.RuleConfig{
			{Tools: []string{"ReadMcpResourceTool"}, Effect: "ask"},
			{Tools: []string{"ReadMcpResourceTool"}, Resources: []string{"test"}, Effect: "deny"},
			{Tools: []string{"mcp__test"}, Effect: "deny"},
		})
		if !strings.HasPrefix(note, "Full contents of resource:\n") || row["detail"] != "" || row["type"] != "mcp_resource" {
			t.Fatalf("note %q row %v", note, row)
		}
	})
	t.Run("denied", func(t *testing.T) {
		t.Parallel()
		note, row := run(t, []config.RuleConfig{{Tools: []string{"ReadMcpResourceTool"}, Effect: "deny"}})
		if want := `<mcp-resource server="test" uri="test://hello">(Not read: this session's permissions do not allow it)</mcp-resource>`; !strings.HasPrefix(note, want) {
			t.Fatalf("note %q", note)
		}
		if row["type"] != "mcp_resource" || row["detail"] != "denied" || row["server"] != "test" {
			t.Fatalf("row %v", row)
		}
	})
}
