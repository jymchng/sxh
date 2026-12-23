package extmodule_test

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// EXT-10: MCP elicitation, deferred tool definitions (ToolSearch),
// auto-backgrounding and channels, end to end over the daemon socket.

// submit starts a turn without waiting for it.
func (e *env) submit(sid, input string) *client.Turn {
	e.t.Helper()
	tr, err := e.c.TurnSubmitWith(context.Background(), sid, input, client.SubmitOptions{})
	if err != nil {
		e.t.Fatal(err)
	}
	return tr
}

// pendingElicitation waits for the session's pending elicitation.
func (e *env) pendingElicitation(sid string) client.Interaction {
	e.t.Helper()
	var found client.Interaction
	waitFor(e.t, "a pending elicitation", func() bool {
		list, err := e.c.InteractionList(context.Background(), client.InteractionListOptions{SessionID: sid, State: client.InteractionPending})
		if err != nil {
			return false
		}
		for _, in := range list {
			if in.Kind == client.InteractionElicitation {
				found = in
				return true
			}
		}
		return false
	})
	return found
}

// lastToolResult is the text of the last tool result in a request.
func lastToolResult(req providers.Request) string {
	out := ""
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if tr, ok := b.(providers.ToolResultBlock); ok {
				out = tr.Content
			}
		}
	}
	return out
}

func ext10Env(t *testing.T, channel bool, configure func(c *config.Config)) *env {
	return newEnv(t, envOpts{interactions: true, modules: func() []application.Module { return []application.Module{&application.ProcsModule{}} }, configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"test": mcpExtendedConfig(channel)}
		allowMCP(c)
		if configure != nil {
			configure(c)
		}
	}})
}

// TestMCPElicitationAccept: the server's elicitation/create becomes a
// pending interaction of kind elicitation tied to the tool call; the
// accepted form reaches the server as {action: accept, content}.
func TestMCPElicitationAccept(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__ask", Args: json.RawMessage(`{"message":"Who are you?"}`)},
		fake.TextStep{Chunks: []string{"thanks"}},
	)
	tr := e.submit(sid, "ask me")
	in := e.pendingElicitation(sid)
	if in.TurnID != tr.ID || in.CallID != "c1" || in.RequiredRole != "controller" {
		t.Fatalf("interaction = %+v", in)
	}
	p, err := in.Elicitation()
	if err != nil {
		t.Fatal(err)
	}
	if p.Server != "test" || p.Message != "Who are you?" || p.Tool != "ask" || p.Mode != "form" || !strings.Contains(string(p.RequestedSchema), `"Your name"`) {
		t.Fatalf("payload = %+v", p)
	}
	// An invalid form is refused and the interaction stays pending.
	if _, err := e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "accept", Content: map[string]any{"age": 3}}, ""); rpcCode(err) != -32602 {
		t.Fatalf("answer without the required name: %v", err)
	}
	if _, err := e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "accept", Content: map[string]any{"name": "Ada", "age": 36, "color": "green"}}, ""); err != nil {
		t.Fatal(err)
	}
	got := e.waitTurn(sid, tr.ID)
	if got.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", got.Status, got.Error)
	}
	reqs := e.d.Fake().Requests()
	res := lastToolResult(reqs[len(reqs)-1])
	if !strings.HasPrefix(res, "action=accept content=") || !strings.Contains(res, `"name":"Ada"`) || !strings.Contains(res, `"age":36`) {
		t.Fatalf("server saw %q", res)
	}
}

// TestMCPElicitationURLMode: a url-mode elicitation/create (MCP
// 2025-11-25) is a pending interaction with the URL; accept answers
// {action: accept} without content, the server's
// notifications/elicitation/complete reaches the session as
// mcp.elicitation_complete, and roots/list answers the workspace.
func TestMCPElicitationURLMode(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__ask_url", Args: json.RawMessage(`{"url":"https://example.com/login?state=s1"}`)},
		fake.ToolCallStep{CallID: "c2", Tool: "mcp__test__roots", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"thanks"}},
	)
	tr := e.submit(sid, "sign me in")
	in := e.pendingElicitation(sid)
	p, err := in.Elicitation()
	if err != nil {
		t.Fatal(err)
	}
	if p.Server != "test" || p.Mode != "url" || p.URL != "https://example.com/login?state=s1" || p.ElicitationID != "elicit-url-1" || p.Message != "Please sign in to continue" || p.Tool != "ask_url" {
		t.Fatalf("payload = %+v", p)
	}
	if _, err := e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "accept", Content: map[string]any{"x": 1}}, ""); rpcCode(err) != -32602 {
		t.Fatalf("url answer with content: %v", err)
	}
	if _, err := e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "accept"}, ""); err != nil {
		t.Fatal(err)
	}
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", got.Status, got.Error)
	}
	reqs := e.d.Fake().Requests()
	var results []string
	for _, m := range reqs[len(reqs)-1].Messages {
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok {
				results = append(results, r.Content)
			}
		}
	}
	if len(results) != 2 || results[0] != `action=accept result={"action":"accept"}` {
		t.Fatalf("tool results = %q", results)
	}
	if want := `{"roots":[{"uri":"file://` + e.ws + `"}]}`; results[1] != want {
		t.Fatalf("roots = %s, want %s", results[1], want)
	}
}

// TestMCPElicitationDeclineAndCancel: decline is an answer; Esc
// (interaction.cancel) answers the server with action cancel.
func TestMCPElicitationDeclineAndCancel(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	for _, tc := range []struct{ name, want string }{{"decline", "action=decline"}, {"cancel", "action=cancel"}} {
		e.d.Fake().SetSteps(
			fake.ToolCallStep{CallID: "c-" + tc.name, Tool: "mcp__test__ask", Args: json.RawMessage(`{}`)},
			fake.TextStep{Chunks: []string{"ok"}},
		)
		tr := e.submit(sid, tc.name)
		in := e.pendingElicitation(sid)
		var err error
		if tc.name == "decline" {
			_, err = e.c.InteractionAnswer(ctx, in.ID, client.ElicitationAnswer{Action: "decline"}, "")
		} else {
			_, err = e.c.InteractionCancel(ctx, in.ID, "dismissed")
		}
		if err != nil {
			t.Fatal(err)
		}
		if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
			t.Fatalf("%s: turn = %s (%s)", tc.name, got.Status, got.Error)
		}
		reqs := e.d.Fake().Requests()
		if res := lastToolResult(reqs[len(reqs)-1]); res != tc.want {
			t.Fatalf("%s: server saw %q", tc.name, res)
		}
	}
}

// TestMCPToolSearch: with mcp.tool_search on (the default), MCP schemas are left out
// of the request, their names are listed in the system prompt, and
// ToolSearch loads a schema that is then offered on the next call.
func TestMCPToolSearch(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, func(c *config.Config) { c.MCP.ToolSearch = "" })
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "s1", Tool: "ToolSearch", Args: json.RawMessage(`{"query":"select:mcp__test__echo,mcp__test__nope"}`)},
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__echo", Args: json.RawMessage(`{"text":"found"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.run(e.c, sid, "use echo")
	if tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d", len(reqs))
	}
	names0 := toolNames(reqs[0])
	if contains(names0, "mcp__test__echo") || !contains(names0, "ToolSearch") || contains(names0, "mcp_task_stop") {
		t.Fatalf("first request tools = %v", names0)
	}
	if !strings.Contains(modelContext(reqs[0]), "The following deferred tools are now available via ToolSearch.") || !strings.Contains(modelContext(reqs[0]), "\nmcp__test__echo\n") {
		t.Fatalf("deferred names not announced: %q", modelContext(reqs[0]))
	}
	res := lastToolResult(reqs[1])
	if !strings.HasPrefix(res, "<functions>\n<function>{\"description\": ") || !strings.Contains(res, `"name": "mcp__test__echo", "parameters": {`) || strings.Contains(res, "mcp__test__nope") {
		t.Fatalf("ToolSearch result = %q", res)
	}
	if names1 := toolNames(reqs[1]); !contains(names1, "mcp__test__echo") || contains(names1, "mcp__test__ask") {
		t.Fatalf("after ToolSearch tools = %v", names1)
	}
	if !strings.Contains(lastToolResult(reqs[2]), "echo: found") {
		t.Fatalf("echo result = %q", lastToolResult(reqs[2]))
	}
	if strings.Contains(reqText(reqs[2]), "no longer available") || strings.Count(modelContext(reqs[2]), "\nmcp__test__echo\n") != 1 {
		t.Fatalf("a loaded tool left the deferred list (Claude Code lists every deferred tool, announced once)")
	}

	// tool_search auto with small definitions defers nothing (the MCP
	// tools and the built-ins are counted together, as Claude Code's
	// tst-auto), and ToolSearch goes.
	e2 := ext10Env(t, false, func(c *config.Config) { c.MCP.ToolSearch = "auto" })
	sid2 := e2.session(e2.c, "admin")
	e2.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	e2.run(e2.c, sid2, "hello")
	r := e2.d.Fake().Requests()[0]
	if names := toolNames(r); !contains(names, "mcp__test__echo") || contains(names, "ToolSearch") || strings.Contains(modelContext(r), "deferred tools") {
		t.Fatalf("auto mode: tools = %v", names)
	}
	// "false" defers nothing either.
	e3 := ext10Env(t, false, func(c *config.Config) { c.MCP.ToolSearch = "false" })
	sid3 := e3.session(e3.c, "admin")
	e3.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	e3.run(e3.c, sid3, "hello")
	r = e3.d.Fake().Requests()[0]
	if names := toolNames(r); !contains(names, "mcp__test__echo") || contains(names, "ToolSearch") || strings.Contains(modelContext(r), "deferred tools") {
		t.Fatalf("off: tools = %v", names)
	}
}

// TestMCPAutoBackground: a call running past mcp.auto_background moves
// to the background as an MCP task; the turn goes on, the result arrives
// as an automatic input, and the durable events record the task.
var movedRE = regexp.MustCompile(`^MCP tool "test/slow" is still running after [0-9]+s\. It was moved to the background as task mcpt_`)

func TestMCPAutoBackground(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, func(c *config.Config) { c.MCP.AutoBackground = "300ms" })
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__slow", Args: json.RawMessage(`{"ms":1500}`)},
		fake.TextStep{Chunks: []string{"working on it"}},
		fake.TextStep{Chunks: []string{"got the result"}},
	)
	tr := e.run(e.c, sid, "be slow")
	if tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	moved := lastToolResult(reqs[1])
	// The elapsed time is wall-clock: 0s normally, 1s on a loaded machine.
	if !movedRE.MatchString(moved) ||
		!strings.Contains(moved, `use TaskStop with task_id "mcpt_`) {
		t.Fatalf("moved text = %q", moved)
	}
	if names := toolNames(reqs[1]); !contains(names, "TaskStop") && !strings.Contains(modelContext(reqs[1]), "\nTaskStop\n") {
		t.Fatalf("TaskStop not offered while the task runs: %v", names)
	}
	tasks, err := e.c.MCPTasks(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Server != "test" || tasks[0].Tool != "slow" || tasks[0].CallID != "c1" {
		t.Fatalf("tasks = %+v", tasks)
	}
	waitFor(t, "the task notice turn", func() bool { return len(e.d.Fake().Requests()) >= 3 })
	notice := reqText(e.d.Fake().Requests()[2])
	if !strings.Contains(notice, "MCP task "+tasks[0].ID+" (test/slow) completed.") || !strings.Contains(notice, "slow done after 1500ms") {
		t.Fatalf("notice = %s", notice)
	}
	started, ended := e.events(sid, "mcp.task_started"), e.events(sid, "mcp.task_ended")
	if len(started) != 1 || started[0]["task_id"] != tasks[0].ID || started[0]["call_id"] != "c1" {
		t.Fatalf("task_started = %v", started)
	}
	waitFor(t, "mcp.task_ended", func() bool { ended = e.events(sid, "mcp.task_ended"); return len(ended) == 1 })
	if ended[0]["status"] != "completed" || ended[0]["task_id"] != tasks[0].ID {
		t.Fatalf("task_ended = %v", ended)
	}
	if tasks, _ = e.c.MCPTasks(ctx, sid); tasks[0].Status != "completed" || tasks[0].EndedAt == nil {
		t.Fatalf("tasks after = %+v", tasks)
	}
}

// TestMCPTaskStop: mcp.task_stop (a client) and mcp_task_stop (the
// model) cancel a background call.
func TestMCPTaskStop(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, func(c *config.Config) { c.MCP.AutoBackground = "200ms" })
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetOnExhausted("echo")

	// A client stops the first task: the model is told with the user's
	// next message, and no turn starts for it (Claude Code 2.1.353).
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__slow", Args: json.RawMessage(`{"ms":60000}`)},
		fake.TextStep{Chunks: []string{"waiting"}},
	)
	e.run(e.c, sid, "slow one")
	tasks, err := e.c.MCPTasks(ctx, sid)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	if err := e.c.Do(ctx, "mcp.task_stop", map[string]any{"session_id": sid, "task_id": ""}, nil); rpcCode(err) != -32602 {
		t.Fatalf("stop without task_id: %v", err)
	}
	if _, _, err := e.c.MCPTaskStop(ctx, sid, "mcpt_nope"); rpcCode(err) != -32602 {
		t.Fatalf("stop unknown task: %v", err)
	}
	task, stopped, err := e.c.MCPTaskStop(ctx, sid, tasks[0].ID)
	if err != nil || !stopped || task.ID != tasks[0].ID {
		t.Fatalf("stop = %+v %v %v", task, stopped, err)
	}
	var ended []map[string]any
	waitFor(t, "mcp.task_ended", func() bool { ended = e.events(sid, "mcp.task_ended"); return len(ended) == 1 })
	if ended[0]["status"] != "stopped" || ended[0]["by"] != "user" {
		t.Fatalf("task_ended = %v", ended)
	}
	// (reqText is JSON: quotes are escaped, tags are not matched here.)
	stopNotice := `Task \"test/slow\" was stopped by the user. No result will follow. The MCP server may already have done some of the work, or may still finish it.`
	stopNote := "When told to continue, leave this one off, even if no other work is left. Start it again for a new request that needs it."
	time.Sleep(500 * time.Millisecond)
	for _, r := range e.d.Fake().Requests() {
		if strings.Contains(reqText(r), "was stopped by the user") {
			t.Fatal("the user's stop of a task started a turn")
		}
	}
	if _, stopped, _ := e.c.MCPTaskStop(ctx, sid, tasks[0].ID); stopped {
		t.Fatal("a stopped task stopped again")
	}
	waitFor(t, "idle session", func() bool {
		var s struct {
			ActiveTurnID string `json:"current_turn_id"` // session.get names the running turn current_turn_id
		}
		_ = e.c.Do(ctx, "session.get", map[string]any{"session_id": sid}, &s)
		return s.ActiveTurnID == ""
	})

	// The model stops the second task.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c2", Tool: "mcp__test__slow", Args: json.RawMessage(`{"ms":60000}`)},
		fake.TextStep{Chunks: []string{"waiting"}},
	)
	nBefore := len(e.d.Fake().Requests())
	e.run(e.c, sid, "slow two")
	if r := e.d.Fake().Requests()[nBefore]; !strings.Contains(reqText(r), stopNotice) || !strings.Contains(reqText(r), stopNote) || !strings.Contains(reqText(r), "killed") {
		t.Fatalf("the stop notice did not come with the next message:\n%s", reqText(r))
	}
	tasks, _ = e.c.MCPTasks(ctx, sid)
	if len(tasks) != 2 || tasks[1].Status != "running" {
		t.Fatalf("tasks = %+v", tasks)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c3", Tool: "TaskStop", Args: json.RawMessage(`{"task_id":"` + tasks[1].ID + `"}`)},
		fake.TextStep{Chunks: []string{"stopped"}},
	)
	n := len(e.d.Fake().Requests())
	if tr := e.run(e.c, sid, "stop it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	if res := lastToolResult(reqs[n+1]); res != `{"message":"Task `+tasks[1].ID+" (“test/slow”) is stopped. Cancellations are fire and forget, so there is no confirmation from the MCP server, and it may already have done some of the work. Only check on it if the user asks."+`","task_id":"`+tasks[1].ID+`","task_type":"mcp_task","command":"test/slow"}` {
		t.Fatalf("TaskStop result = %q", res)
	}
	waitFor(t, "second mcp.task_ended", func() bool { ended = e.events(sid, "mcp.task_ended"); return len(ended) == 2 })
	if ended[1]["status"] != "stopped" || ended[1]["by"] != "agent" {
		t.Fatalf("task_ended = %v", ended[1])
	}
	time.Sleep(300 * time.Millisecond)
	if len(e.d.Fake().Requests()) != n+2 {
		t.Fatalf("a notice followed the model's own stop: %d requests", len(e.d.Fake().Requests()))
	}
}

// TestMCPChannels: a server listed in mcp.channels pushes a channel
// message; it reaches the session as <channel source=...> input. An
// unlisted server's messages are dropped.
func TestMCPChannels(t *testing.T) {
	t.Parallel()
	for _, listed := range []bool{true, false} {
		e := ext10Env(t, true, func(c *config.Config) {
			if listed {
				c.MCP.Channels = []string{"test"}
			}
		})
		sid := e.session(e.c, "admin")
		e.d.Fake().SetSteps(
			fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__channel", Args: json.RawMessage(`{"text":"hello from chat"}`)},
			fake.TextStep{Chunks: []string{"sent"}},
			fake.TextStep{Chunks: []string{"read it"}},
		)
		if tr := e.run(e.c, sid, "push"); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
		}
		if !listed {
			time.Sleep(500 * time.Millisecond)
			if n := len(e.d.Fake().Requests()); n != 2 {
				t.Fatalf("unlisted server's message delivered: %d requests", n)
			}
			continue
		}
		waitFor(t, "the channel turn", func() bool { return len(e.d.Fake().Requests()) >= 3 })
		r := e.d.Fake().Requests()[2]
		last := r.Messages[len(r.Messages)-1]
		txt := ""
		if tb, ok := last.Blocks[0].(providers.TextBlock); ok {
			txt = tb.Text
		}
		if txt != "<channel source=\"test\" chat_id=\"42\">\nhello from chat\n</channel>" {
			t.Fatalf("channel input = %s", txt)
		}
	}
}

// TestMCPRequiresUserInteraction: a tool its server marks with
// _meta["anthropic/requiresUserInteraction"] asks even when an allow
// rule covers it (Claude Code: such a tool is never auto-approved).
func TestMCPRequiresUserInteraction(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c0", Tool: "mcp__test__echo", Args: json.RawMessage(`{"text":"plain"}`)},
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__interactive", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.submit(sid, "go")
	ap := pendingApproval(t, e, sid)
	if ap.Tool != "mcp__test__interactive" {
		t.Fatalf("approval = %+v", ap)
	}
	if _, err := e.c.PermissionDecide(ctx, ap.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", got.Status, got.Error)
	}
	reqs := e.d.Fake().Requests()
	if res := lastToolResult(reqs[len(reqs)-1]); res != "interactive ran" {
		t.Fatalf("result = %q", res)
	}
}

// TestMCPResourceTools: ListMcpResourcesTool and ReadMcpResourceTool
// with Claude Code's result shapes (captured from 2.1.339).
func TestMCPResourceTools(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, nil)
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "ListMcpResourcesTool", Args: json.RawMessage(`{}`)},
		fake.ToolCallStep{CallID: "c2", Tool: "ListMcpResourcesTool", Args: json.RawMessage(`{"server":"nope"}`)},
		fake.ToolCallStep{CallID: "c3", Tool: "ReadMcpResourceTool", Args: json.RawMessage(`{"server":"test","uri":"test://hello"}`)},
		fake.ToolCallStep{CallID: "c4", Tool: "ReadMcpResourceDirTool", Args: json.RawMessage(`{"server":"test","uri":"test://dir"}`)},
		fake.ToolCallStep{CallID: "c5", Tool: "ReadMcpResourceDirTool", Args: json.RawMessage(`{"server":"nope","uri":"test://dir"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "resources"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	var results []string
	for _, m := range reqs[len(reqs)-1].Messages {
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok {
				results = append(results, r.Content)
			}
		}
	}
	want := []string{
		`[{"name":"hello","uri":"test://hello","description":"A greeting.","mimeType":"text/plain","server":"test"}]`,
		`Server "nope" not found. Available servers: test`,
		`{"contents":[{"uri":"test://hello","mimeType":"text/plain","text":"hello from the test server"}]}`,
		`Directory listing is not enabled in this build.`,
		`Server "nope" not found. Available servers: test`,
	}
	if len(results) != len(want) {
		t.Fatalf("results = %q", results)
	}
	for i := range want {
		if results[i] != want[i] {
			t.Errorf("result %d = %s\nwant       %s", i, results[i], want[i])
		}
	}
}

// TestMCPReadOnlyCallsRunInParallel: the calls of one response to a
// tool with readOnlyHint run at the same time; other tools one after
// another (captured from Claude Code 2.1.339 with two 3 s calls).
func TestMCPReadOnlyCallsRunInParallel(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, nil)
	sid := e.session(e.c, "admin")
	run := func(tool string) time.Duration {
		e.d.Fake().SetSteps(
			fake.MultiToolCallStep{Calls: []fake.ToolCall{
				{ID: tool + "1", Name: "mcp__test__" + tool, Args: json.RawMessage(`{"ms":700}`)},
				{ID: tool + "2", Name: "mcp__test__" + tool, Args: json.RawMessage(`{"ms":700}`)},
				{ID: tool + "3", Name: "mcp__test__" + tool, Args: json.RawMessage(`{"ms":700}`)},
			}},
			fake.TextStep{Chunks: []string{"done"}},
		)
		start := time.Now()
		if tr := e.run(e.c, sid, tool); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
		}
		return time.Since(start)
	}
	// The first call starts the server: not measured.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "warm", Tool: "mcp__test__echo", Args: json.RawMessage(`{"text":"warm"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "warm"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	// The server says how many calls ran at once (a time bound would
	// fail on a busy machine).
	run("slow_ro")
	reqs := e.d.Fake().Requests()
	n := 0
	for _, m := range reqs[len(reqs)-1].Messages {
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok && r.Content == "slow_ro done (3 at once)" {
				n++
			}
		}
	}
	if n == 0 {
		t.Fatal("the three read-only calls did not run at the same time")
	}
	if d := run("slow"); d < 2100*time.Millisecond {
		t.Fatalf("three plain calls took %v: not one after another", d)
	}
}

// CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY limits the read-only calls of
// one response that run at the same time, as Claude Code's callSlots.
func TestMCPReadOnlyCallsHonourConcurrencyLimit(t *testing.T) {
	t.Setenv("CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY", "2")
	e := ext10Env(t, false, nil)
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "warm", Tool: "mcp__test__echo", Args: json.RawMessage(`{"text":"warm"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "warm"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	e.d.Fake().SetSteps(
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "r1", Name: "mcp__test__slow_ro", Args: json.RawMessage(`{"ms":700}`)},
			{ID: "r2", Name: "mcp__test__slow_ro", Args: json.RawMessage(`{"ms":700}`)},
			{ID: "r3", Name: "mcp__test__slow_ro", Args: json.RawMessage(`{"ms":700}`)},
		}},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "three"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	var got []string
	for _, m := range reqs[len(reqs)-1].Messages {
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok && strings.HasPrefix(r.Content, "slow_ro done") {
				got = append(got, r.Content)
			}
		}
	}
	all := strings.Join(got, "\n")
	if len(got) != 3 || strings.Contains(all, "(3 at once)") || !strings.Contains(all, "(2 at once)") {
		t.Fatalf("results with a limit of 2:\n%s", all)
	}
}

// D347-17 (Claude Code 2.1.347): a channel message the server pushes
// before sxh has listed its tools (right after initialize) is
// delivered, not dropped as from a server without claude/channel.
func TestMCPChannelMessageBeforeToolsListed(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, true, func(c *config.Config) {
		srv := c.MCP.Servers["test"]
		srv.Env[mcptest.EnvVar] += ",earlychannel"
		c.MCP.Servers["test"] = srv
		c.MCP.Channels = []string{"test"}
	})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__echo", Args: json.RawMessage(`{"text":"warm"}`)},
		fake.TextStep{Chunks: []string{"connected"}},
		fake.TextStep{Chunks: []string{"read it"}},
	)
	if tr := e.run(e.c, sid, "connect"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	var txt string
	waitFor(t, "the early channel message", func() bool {
		for _, r := range e.d.Fake().Requests() {
			for _, m := range r.Messages {
				for _, b := range m.Blocks {
					if tb, ok := b.(providers.TextBlock); ok && strings.Contains(tb.Text, "early message") {
						txt = tb.Text
						return true
					}
				}
			}
		}
		return false
	})
	if txt != "<channel source=\"test\">\nearly message\n</channel>" {
		t.Fatalf("channel input = %s", txt)
	}
}
