package agents_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// Child decisions (hub_child_decisions): a client attached to an
// ancestor decides a descendant's prompt with the ordinary methods,
// without attaching to the descendant.

const childQuestion = `{"questions":[{"question":"Which database?","header":"DB","options":[{"label":"SQLite"},{"label":"Postgres"}]}]}`

var dbAnswer = client.QuestionAnswer{Answers: map[string]any{"Which database?": "SQLite"}}

func rpcCode(err error) int {
	var re *client.RPCError
	if errors.As(err, &re) {
		return re.Code
	}
	return 0
}

// attention waits for the requested subagent.attention of an
// interaction in sessionID and returns its payload.
func (h *harness) attention(sessionID, interactionKind string) map[string]any {
	h.t.Helper()
	var att map[string]any
	h.eventually("subagent.attention "+interactionKind, func() bool {
		for _, e := range h.events(sessionID, "subagent.attention") {
			if p := payload(e); p["state"] == "requested" && p["interaction_kind"] == interactionKind {
				att = p
				return true
			}
		}
		return false
	})
	return att
}

// decidedFrom returns decided_from_session_id of the session's durable
// event of the given type ("" when absent).
func (h *harness) decidedFrom(sessionID, typ string) string {
	h.t.Helper()
	evs := h.events(sessionID, typ)
	if len(evs) != 1 {
		h.t.Fatalf("%s events in %s: %d", typ, sessionID, len(evs))
	}
	v, _ := payload(evs[0])["decided_from_session_id"].(string)
	return v
}

// A grandchild's plan is decided by an approver of the root: an
// observer of the root is denied, an unrelated session's controller is
// unauthorized, and a weak direct attachment on the grandchild does not
// hide the root's role. The durable decision names the root. (A
// subagent is not offered AskUserQuestion, as in Claude Code: its
// decisions are plans and permissions.)
func TestRootControllerAnswersGrandchildQuestion(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.MaxDepth = 2 })
	caps, err := h.c.Capabilities(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"subagents", "background_agents", "agent_definitions", "session_tree",
		"session_overview", "global_events", "messaging", "hub_child_decisions", "agent_mentions"} {
		if !caps.Has(f) {
			t.Errorf("runtime.capabilities lacks %q", f)
		}
	}
	for _, m := range []string{"session.tree", "agent.cancel", "agent.definitions.list", "session.overview",
		"events.subscribe_all", "events.unsubscribe_all", "session.send_message", "session.messages", "session.peers"} {
		if !caps.HasMethod(m) {
			t.Errorf("runtime.capabilities lacks method %q", m)
		}
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "root", Match: "^top$", Steps: []fake.ScriptStep{calls(taskCall("c1", "middle", "MIDDLE", false)), text("x")}},
		{Name: "middle", Match: "^MIDDLE$", Steps: []fake.ScriptStep{calls(taskCall("c2", "leaf", "ASK", false)), text("y")}},
		{Name: "leaf", Match: "^ASK$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "q1", Name: "ExitPlanMode", Args: json.RawMessage(`{"plan":"# Plan\n1. Write notes.txt"}`)}),
			text("answered"),
		}},
	}})
	root := h.session("root", "approver")
	if _, err := h.c.SessionConfigure(h.ctx, root, client.ConfigureOptions{PermissionMode: client.String(client.ModePlan)}); err != nil {
		t.Fatal(err)
	}
	observer := h.d.Client(t, client.Options{ClientID: "root-observer"})
	if _, err := observer.SessionAttach(h.ctx, root, "observer"); err != nil {
		t.Fatal(err)
	}
	stranger := h.d.Client(t, client.Options{ClientID: "stranger"})
	other, err := stranger.SessionCreate(h.ctx, "other", h.ws, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stranger.SessionAttach(h.ctx, other["id"].(string), "controller"); err != nil {
		t.Fatal(err)
	}
	tid := h.submit(root, "top")

	att := h.attention(root, "plan")
	middle := h.children(root)[0]
	if hasTool(h.req("leaf", 0), "AskUserQuestion") || hasTool(h.req("middle", 0), "AskUserQuestion") {
		t.Fatal("a subagent is offered AskUserQuestion")
	}
	leaf := h.children(middle)[0]
	if att["child_session_id"] != leaf || att["via_session_id"] != middle {
		t.Fatalf("attention %v", att)
	}
	id := att["interaction_id"].(string)
	reject := client.PlanDecision{Approved: false}

	if _, err := observer.InteractionAnswer(h.ctx, id, reject, ""); rpcCode(err) != -32004 {
		t.Fatalf("root observer answered: %v", err)
	}
	if _, err := observer.InteractionCancel(h.ctx, id, ""); rpcCode(err) != -32004 {
		t.Fatalf("root observer cancelled: %v", err)
	}
	if _, err := stranger.InteractionAnswer(h.ctx, id, reject, ""); rpcCode(err) != -32000 {
		t.Fatalf("unrelated controller answered: %v", err)
	}
	// A direct observer attachment on the leaf: the stronger root role
	// still applies.
	if _, err := h.c.SessionAttach(h.ctx, leaf, "observer"); err != nil {
		t.Fatal(err)
	}
	got, err := h.c.InteractionAnswer(h.ctx, id, reject, "")
	if err != nil || got.State != client.InteractionAnswered {
		t.Fatalf("root approver: %v %+v", err, got)
	}
	h.waitTurn(root, tid, "COMPLETED")

	if v := h.decidedFrom(leaf, "interaction.answered"); v != root {
		t.Fatalf("decided_from_session_id = %q, want root %s", v, root)
	}
	h.eventually("resolved mirror with decider", func() bool {
		for _, e := range h.events(root, "subagent.attention") {
			if p := payload(e); p["state"] == "resolved" && p["interaction_id"] == id {
				return p["decided_from_session_id"] == root
			}
		}
		return false
	})
}

// A child's plan needs an approver: a controller of the parent is
// denied, an approver of the parent decides it.
func TestChildPlanNeedsApproverOnParent(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^plan it$", Steps: []fake.ScriptStep{calls(taskCall("c1", "planner", "PLAN", false)), text("parent done")}},
		{Name: "child", Match: "^PLAN$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "p1", Name: "ExitPlanMode", Args: json.RawMessage(`{"plan":"# Plan\n1. Write notes.txt"}`)}),
			text("child done"),
		}},
	}})
	parent := h.session("parent", "controller")
	approver := h.d.Client(t, client.Options{ClientID: "parent-approver"})
	if _, err := approver.SessionAttach(h.ctx, parent, "approver"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.SessionConfigure(h.ctx, parent, client.ConfigureOptions{PermissionMode: client.String(client.ModePlan)}); err != nil {
		t.Fatal(err)
	}
	tid := h.submit(parent, "plan it")

	att := h.attention(parent, "plan")
	child := h.children(parent)[0]
	id := att["interaction_id"].(string)
	reject := client.PlanDecision{Approved: false}
	if _, err := h.c.InteractionAnswer(h.ctx, id, reject, ""); rpcCode(err) != -32004 {
		t.Fatalf("parent controller decided a child plan: %v", err)
	}
	got, err := approver.InteractionAnswer(h.ctx, id, reject, "")
	if err != nil || got.State != client.InteractionAnswered {
		t.Fatalf("parent approver: %v %+v", err, got)
	}
	h.waitTurn(parent, tid, "COMPLETED")
	if v := h.decidedFrom(child, "interaction.answered"); v != parent {
		t.Fatalf("decided_from_session_id = %q, want %s", v, parent)
	}
}

// No inherited rights outside subagent lineage: the origin of a fork
// and a sibling of a child get nothing. A decision by a client attached
// to the session itself carries no decided_from_session_id.
func TestChildDecisionsDenyForkOriginAndSibling(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "warm", Match: "^warm$", Steps: []fake.ScriptStep{text("warm")}},
		{Name: "forkask", Match: "^FORKASK$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "q1", Name: "AskUserQuestion", Args: json.RawMessage(childQuestion)}),
			text("fork answered"),
		}},
		{Name: "parent", Match: "^spawn two$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "asker", "SIBASK", true), taskCall("c2", "idler", "IDLE", true)),
			text("spawned"),
		}},
		{Name: "sibask", Match: "^SIBASK$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "q2", Name: "ExitPlanMode", Args: json.RawMessage(`{"plan":"# Plan\n1. Write notes.txt"}`)}),
			text("sibling answered"),
		}},
		{Name: "idle", Match: "^IDLE$", Steps: []fake.ScriptStep{text("idle")}},
		{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}, Then: "repeat_last"},
	}})

	// Fork: h.c controls and approves the origin, another client drives
	// the fork.
	origin := h.session("origin", "approver")
	h.waitTurn(origin, h.submit(origin, "warm"), "COMPLETED")
	fork, err := h.c.SessionFork(h.ctx, origin, client.ForkOptions{Name: "fork"})
	if err != nil {
		t.Fatal(err)
	}
	forker := h.d.Client(t, client.Options{ClientID: "fork-driver"})
	if _, err := forker.SessionAttach(h.ctx, fork.ID, "controller"); err != nil {
		t.Fatal(err)
	}
	ftr, err := forker.TurnSubmitWith(h.ctx, fork.ID, "FORKASK", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var fq string
	h.eventually("fork question", func() bool {
		list, err := forker.InteractionList(h.ctx, client.InteractionListOptions{SessionID: fork.ID})
		if err == nil && len(list) == 1 {
			fq = list[0].ID
		}
		return fq != ""
	})
	if _, err := h.c.InteractionAnswer(h.ctx, fq, dbAnswer, ""); rpcCode(err) != -32000 {
		t.Fatalf("fork origin answered the fork's question: %v", err)
	}
	if _, err := forker.InteractionAnswer(h.ctx, fq, dbAnswer, ""); err != nil {
		t.Fatalf("fork controller: %v", err)
	}
	h.waitTurn(fork.ID, ftr.ID, "COMPLETED")
	if v := h.decidedFrom(fork.ID, "interaction.answered"); v != "" {
		t.Fatalf("direct decision carries decided_from_session_id %q", v)
	}

	// Sibling: a controller of one child cannot decide the other's
	// plan; the parent's approver can.
	parent := h.session("parent", "approver")
	if _, err := h.c.SessionConfigure(h.ctx, parent, client.ConfigureOptions{PermissionMode: client.String(client.ModePlan)}); err != nil {
		t.Fatal(err)
	}
	tid := h.submit(parent, "spawn two")
	att := h.attention(parent, "plan")
	asker := att["child_session_id"].(string)
	var idler string
	h.eventually("two children", func() bool {
		kids := h.children(parent)
		if len(kids) != 2 {
			return false
		}
		for _, k := range kids {
			if k != asker {
				idler = k
			}
		}
		return idler != ""
	})
	sib := h.d.Client(t, client.Options{ClientID: "sibling"})
	if _, err := sib.SessionAttach(h.ctx, idler, "controller"); err != nil {
		t.Fatal(err)
	}
	id := att["interaction_id"].(string)
	planNo := client.PlanDecision{Approved: false}
	if _, err := sib.InteractionAnswer(h.ctx, id, planNo, ""); rpcCode(err) != -32000 {
		t.Fatalf("sibling controller answered: %v", err)
	}
	if _, err := sib.InteractionCancel(h.ctx, id, ""); rpcCode(err) != -32000 {
		t.Fatalf("sibling controller cancelled: %v", err)
	}
	if _, err := h.c.InteractionAnswer(h.ctx, id, planNo, ""); err != nil {
		t.Fatalf("parent approver: %v", err)
	}
	h.waitTurn(parent, tid, "COMPLETED")
	if v := h.decidedFrom(asker, "interaction.answered"); v != parent {
		t.Fatalf("decided_from_session_id = %q, want %s", v, parent)
	}
}
