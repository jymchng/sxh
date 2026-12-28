package agents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/teams"
)

func teamsOn(c *config.Config) { c.Agents.AgentTeams = true }

func spawnCall(id, name, description, prompt string) fake.ToolCall {
	args, _ := json.Marshal(map[string]any{"description": description, "prompt": prompt, "name": name})
	return fake.ToolCall{ID: id, Name: "Agent", Args: args}
}

func messageCall(id, to, summary string, message any) fake.ToolCall {
	args, _ := json.Marshal(map[string]any{"to": to, "summary": summary, "message": message})
	return fake.ToolCall{ID: id, Name: "SendMessage", Args: args}
}

// AGENT-16 / MSG-22 (Claude Code 2.1.339, captured live): with agent
// teams on, the lead's Agent call with a name spawns a teammate of team
// session-<id8>; the teammate gets the lead's prompt in a
// <teammate-message> envelope, the teammate system prompt, and an
// always-loaded SendMessage; its messages and its idle notification
// reach the lead's mailbox and are delivered framed as another
// session's message.
func TestAgentTeamsTeammateMailboxes(t *testing.T) {
	h := start(t, teamsOn)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "mate", "Look around", "MATEGO inspect the repo")), text("spawned"),
		}},
		{Name: "mate", Match: `^<teammate-message teammate_id="team-lead" summary="Look around">`, Steps: []fake.ScriptStep{
			calls(messageCall("m1", "team-lead", "greeting", "Hello lead, starting now")), text("mate report"),
		}},
		{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")

	team := teams.Name(sid)
	if !strings.HasPrefix(team, "session-") || len(team) != len("session-")+8 {
		t.Fatalf("team name %q", team)
	}
	lead := h.req("lead", 0)
	var agentSchema string
	for _, tl := range lead.Tools {
		if tl.Name == "Agent" {
			agentSchema = string(tl.InputSchema)
		}
	}
	for _, k := range []string{`"name":`, `"team_name":`, `"mode":`} {
		if !strings.Contains(agentSchema, k) {
			t.Fatalf("lead Agent schema lacks %s: %s", k, agentSchema)
		}
	}
	if got := lastToolResult(h.req("lead", 1)); !strings.HasPrefix(got, "Spawned successfully.") ||
		!strings.Contains(got, "\nname: mate\nThe agent is now running and will receive instructions via mailbox.") {
		t.Fatalf("spawn result %q", got)
	}

	h.eventually("mate turn", func() bool { return len(h.d.Fake().RequestsFor("mate")) >= 2 })
	mate := h.req("mate", 0)
	for _, want := range []string{ccprompt.IdentityAgent, "# Agent Teammate Communication"} {
		if !strings.Contains(mate.System, want) {
			t.Fatalf("teammate system prompt lacks %q:\n%s", want, mate.System)
		}
	}
	first := conversationOf(mate)[0].Text()
	if !strings.Contains(first, "<teammate-message teammate_id=\"team-lead\" summary=\"Look around\">\nMATEGO inspect the repo\n</teammate-message>") {
		t.Fatalf("teammate first message %q", first)
	}
	hasSend, hasAgent := false, ""
	for _, tl := range mate.Tools {
		switch tl.Name {
		case "SendMessage":
			hasSend = true
		case "Agent":
			hasAgent = tl.Description
		}
	}
	if !hasSend {
		t.Fatalf("teammate has no loaded SendMessage")
	}
	if !strings.Contains(hasAgent, teams.AgentToolTeammateLimit) {
		t.Fatalf("teammate Agent description:\n%s", hasAgent)
	}
	sent := lastToolResult(h.req("mate", 1))
	if !strings.HasPrefix(sent, `{"success":true,"message":"Message sent to team-lead's inbox.`) || !strings.Contains(sent, `"senderColor":"blue"`) {
		t.Fatalf("teammate send result %s", sent)
	}

	// The lead gets the message and the idle notification, framed.
	h.eventually("idle notification", func() bool {
		for _, r := range h.d.Fake().RequestsFor("peer") {
			if strings.Contains(requestText(r), `"type":"idle_notification"`) {
				return true
			}
		}
		return false
	})
	all := ""
	for _, r := range h.d.Fake().RequestsFor("peer") {
		all += requestText(r)
	}
	for _, want := range []string{
		`<teammate-message teammate_id="mate" color="blue" summary="greeting">` + "\nHello lead, starting now\n</teammate-message>",
		`"from":"mate"`, `"idleReason":"available"`, `"result":"mate report"`,
		"This came from another Claude session",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("lead deliveries lack %q:\n%s", want, all)
		}
	}
	// No task notification for a teammate.
	if strings.Contains(all, "<task-notification>") {
		t.Fatalf("teammate sent a task notification:\n%s", all)
	}

	// The team files, as Claude Code's.
	home := filepath.Join(h.d.Dir)
	raw, err := os.ReadFile(findFile(t, home, filepath.Join("teams", team, "config.json")))
	if err != nil {
		t.Fatal(err)
	}
	var cfg teams.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.LeadAgentID != "team-lead@"+team || len(cfg.Members) != 2 || cfg.Members[1].Name != "mate" || cfg.Members[1].Color != "blue" ||
		cfg.Members[1].AgentID != "mate@"+team || cfg.Members[1].BackendType != "in-process" {
		t.Fatalf("team config %s", raw)
	}
	inbox, _ := os.ReadFile(findFile(t, home, filepath.Join("teams", team, "inboxes", "team-lead.json")))
	if strings.TrimSpace(string(inbox)) != "[]" {
		t.Fatalf("lead inbox after delivery %s", inbox)
	}
	if started := h.events(sid, "subagent.started"); len(started) == 0 || payload(started[0])["teammate"] != true || payload(started[0])["name"] != "mate" {
		t.Fatalf("subagent.started %v", started)
	}
}

// Teammates cannot spawn teammates or background agents (Claude Code's
// texts); structured messages need agent teams.
func TestAgentTeamsLimits(t *testing.T) {
	h := start(t, teamsOn)
	bg, _ := json.Marshal(map[string]any{"description": "bg", "prompt": "x", "run_in_background": true})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "mate", "Limits", "LIMITS go")), text("spawned"),
		}},
		{Name: "mate", Match: `^<teammate-message teammate_id="team-lead" summary="Limits">`, Steps: []fake.ScriptStep{
			calls(spawnCall("m1", "other", "nested", "x")),
			calls(fake.ToolCall{ID: "m2", Name: "Agent", Args: bg}),
			text("limits done"),
		}},
		{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	h.eventually("mate turn", func() bool { return len(h.d.Fake().RequestsFor("mate")) >= 3 })
	last := func(i int) string {
		r := h.req("mate", i)
		return lastToolResult(r)
	}
	if got := strings.TrimSpace(last(1)); got != teams.NestedTeammate {
		t.Fatalf("nested teammate: %q", got)
	}
	if got := strings.TrimSpace(last(2)); got != teams.NoBackground {
		t.Fatalf("background from a teammate: %q", got)
	}

	h2 := start(t)
	h2.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "solo", Match: "^go$", Steps: []fake.ScriptStep{
			calls(messageCall("s1", "someone", "", map[string]any{"type": "shutdown_request"})), text("ok"),
		}},
	}})
	s2 := h2.session("solo", "controller")
	h2.waitTurn(s2, h2.submit(s2, "go"), "COMPLETED")
	r := h2.req("solo", 1)
	if got := strings.TrimSpace(lastToolResult(r)); got != teams.ProtocolOff {
		t.Fatalf("protocol message without teams: %q", got)
	}
}

// The shutdown protocol: the lead's shutdown_request reaches the
// teammate with Claude Code's instruction; a response must name the
// pending request.
func TestAgentTeamsShutdown(t *testing.T) {
	h := start(t, teamsOn)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "mate", "Stop me", "STOPME go")), text("spawned"),
		}},
		{Name: "stop", Match: "^stop it$", Steps: []fake.ScriptStep{
			calls(messageCall("c2", "mate", "", map[string]any{"type": "shutdown_request", "reason": "done"})), text("asked"),
		}},
		{Name: "mate", Match: `^<teammate-message teammate_id="team-lead" summary="Stop me">`, Steps: []fake.ScriptStep{text("ready")}},
		{Name: "matestop", Match: `^<teammate-message teammate_id="team-lead">\n\{"type":"shutdown_request"`, Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "m1", Name: "SendMessage", Args: json.RawMessage(`{"to":"team-lead","message":{"type":"shutdown_response","request_id":"REQ","approve":true}}`)}),
			text("bye"),
		}},
		{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	h.eventually("idle", func() bool { return len(h.d.Fake().RequestsFor("peer")) >= 1 })
	h.waitTurn(sid, h.lastTurn(sid), "COMPLETED")
	h.waitTurn(sid, h.submit(sid, "stop it"), "COMPLETED")
	r := h.req("stop", 1)
	res := lastToolResult(r)
	if !strings.HasPrefix(res, `{"success":true,"message":"Shutdown request sent to mate. Request ID: shutdown-`) {
		t.Fatalf("shutdown_request result %s", res)
	}
	h.eventually("teammate gets the request", func() bool { return len(h.d.Fake().RequestsFor("matestop")) >= 1 })
	in := conversationOf(h.req("matestop", 0))
	got := in[len(in)-1].Text()
	if !strings.Contains(got, `"type":"shutdown_request"`) || !strings.Contains(got, `"reason":"done"`) {
		t.Fatalf("teammate shutdown message %q", got)
	}
	// A response naming no pending request is refused (Claude Code's
	// text).
	h.eventually("teammate answers", func() bool { return len(h.d.Fake().RequestsFor("matestop")) >= 2 })
	r = h.req("matestop", 1)
	if got := lastToolResult(r); !strings.HasPrefix(got, `{"success":false,"message":"`+teams.ShutdownUnknownRequest) {
		t.Fatalf("bogus shutdown_response: %s", got)
	}
}

// findFile returns root/<rel> or, when the data directory nests the
// home, the first match below root.
func findFile(t *testing.T, root, rel string) string {
	t.Helper()
	var found string
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && found == "" && strings.HasSuffix(p, string(filepath.Separator)+rel) {
			found = p
		}
		return nil
	})
	if found == "" {
		t.Fatalf("no %s under %s", rel, root)
	}
	return found
}

// A print run with agent teams turned on (Claude Code 2.1.358,
// auto-teams): no teammate can exist, and still the Agent tool takes
// name, team_name and mode, after run_in_background, and SendMessage
// carries the protocol objects and the section on protocol responses.
func TestAgentTeamsToolsInAPrintRun(t *testing.T) {
	h := start(t, teamsOn)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^hello$", Steps: []fake.ScriptStep{text("hi")}},
	}})
	sid := h.headlessSession("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "hello"), "COMPLETED")
	var agentSchema, sendSchema, sendText string
	for _, tl := range h.req("lead", 0).Tools {
		switch tl.Name {
		case "Agent":
			agentSchema = string(tl.InputSchema)
		case "SendMessage":
			sendSchema, sendText = string(tl.InputSchema), tl.Description
		}
	}
	at := func(k string) int { return strings.Index(agentSchema, k) }
	if !(at(`"effort":`) < at(`"run_in_background":`) && at(`"run_in_background":`) < at(`"name":`) &&
		at(`"name":`) < at(`"team_name":`) && at(`"team_name":`) < at(`"mode":`) && at(`"mode":`) < at(`"isolation":`)) || at(`"effort":`) < 0 {
		t.Fatalf("Agent parameters are not in Claude Code's order: %s", agentSchema)
	}
	if !strings.Contains(sendSchema, `"shutdown_request"`) || !strings.Contains(sendSchema, `"plan_approval_response"`) {
		t.Fatalf("SendMessage takes no protocol objects: %s", sendSchema)
	}
	if !strings.Contains(sendText, `busy or idle right now). Exception: when the result says "Message sent to <name>'s inbox", a busy teammate or team lead sees that message only after its current turn ends. A successful send`) {
		t.Fatalf("SendMessage's text has no inbox exception:\n%s", sendText)
	}
	if !strings.Contains(sendText, "\n\n## Protocol responses (legacy)\n\n") {
		t.Fatalf("SendMessage's text has no protocol section:\n%s", sendText)
	}
}

// Structured team messages in a print run with agent teams turned on
// (Claude Code 2.1.358, auto-teams): a shutdown request is taken for any
// name but "main" and written to the inbox of team "default"; the
// answers are refused.
func TestAgentTeamsProtocolInAPrintRun(t *testing.T) {
	h := start(t, teamsOn)
	yes, no := true, false
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^go$", Steps: []fake.ScriptStep{
			calls(messageCall("m1", "nobody", "", map[string]any{"type": "shutdown_request", "reason": "done"})),
			calls(messageCall("m2", "main", "", map[string]any{"type": "shutdown_request"})),
			calls(messageCall("m3", "mate", "", map[string]any{"type": "shutdown_response", "request_id": "r1", "approve": yes})),
			calls(messageCall("m4", "team-lead", "", map[string]any{"type": "shutdown_response", "request_id": "r1", "approve": no})),
			calls(messageCall("m5", "mate", "", map[string]any{"type": "plan_approval_response", "request_id": "r1", "approve": yes})),
			calls(messageCall("m6", "mate", "", map[string]any{"type": "plan_approval_response", "request_id": "r1", "approve": no, "feedback": "no"})),
			calls(messageCall("m7", "mate", "", `{"type":"idle_notification"}`)),
			text("done"),
		}},
	}})
	sid := h.headlessSession("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	for _, want := range []string{
		`{"success":true,"message":"Shutdown request sent to nobody. Request ID: shutdown-`,
		`@nobody","target":"nobody"}`,
		`{"success":false,"message":"No agent named 'main' is reachable.\nA teammate is addressed by its name: check the spelling against your team roster."}`,
		`<tool_use_error>shutdown_response must be sent to "team-lead"</tool_use_error>`,
		`<tool_use_error>reason is required when rejecting a shutdown request</tool_use_error>`,
		`Only the team lead can approve plans. Teammates cannot approve their own or other plans.`,
		`Only the team lead can reject plans. Teammates cannot reject their own or other plans.`,
		`<tool_use_error>message text must not be a teammate lifecycle/task frame (idle/terminated/task/shutdown JSON) — send plain text instead</tool_use_error>`,
	} {
		if !strings.Contains(res, want) {
			t.Fatalf("missing %q in:\n%s", want, res)
		}
	}
	if strings.Contains(res, "expected as `string` but provided as `object`") {
		t.Fatalf("a protocol object was refused as no string:\n%s", res)
	}
}
