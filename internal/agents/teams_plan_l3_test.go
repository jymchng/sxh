package agents_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/teams"
	"github.com/sxh-io/sxh/pkg/client"
)

func exitPlanCall(id, plan string) fake.ToolCall {
	args, _ := json.Marshal(map[string]any{"plan": plan})
	return fake.ToolCall{ID: id, Name: "ExitPlanMode", Args: args}
}

var planRequestIDRe = regexp.MustCompile(`plan_approval-[0-9]+@mate@session-[A-Za-z0-9]{8}`)

func (h *harness) mode(sessionID string) string {
	h.t.Helper()
	m, _, err := h.d.App.PermissionMode(h.ctx, sessionID)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(m)
}

func (h *harness) setMode(sessionID, mode string) {
	h.t.Helper()
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sessionID, "permission_mode": mode}, nil); err != nil {
		h.t.Fatal(err)
	}
}

// submitIdle submits once the session is idle (a teammate's mail may
// start a turn of the lead at any moment).
func (h *harness) submitIdle(sessionID, input string) string {
	h.t.Helper()
	var id string
	h.eventually("submit "+input, func() bool {
		tr, err := h.c.TurnSubmitWith(h.ctx, sessionID, input, client.SubmitOptions{})
		if err != nil {
			return false
		}
		id = tr.ID
		return true
	})
	return id
}

// lastInput is the turn input of a rule's i-th request.
func (h *harness) lastInput(rule string, i int) string {
	h.t.Helper()
	in := conversationOf(h.req(rule, i))
	return in[len(in)-1].Text()
}

// peerText is everything the lead was delivered from its teammates.
func (h *harness) peerText() string {
	all := ""
	for _, r := range h.d.Fake().RequestsFor("peer") {
		all += requestText(r)
	}
	return all
}

// AGENT-16 (Claude Code 2.1.337, bundle): a teammate spawned by a lead
// in plan mode must plan first (planModeRequired). Its ExitPlanMode
// opens no dialog: the plan goes to the lead's mailbox as a
// plan_approval_request, the tool result says so, and the lead's side
// approves by itself with the lead's mode (plan reads default). The
// teammate reads "[Plan Approved] …" and leaves plan mode while the
// lead still plans.
func TestAgentTeamsPlanAutoApproved(t *testing.T) {
	h := start(t, teamsOn)
	const plan = "# Plan\n\n1. Read the code\n2. Write the fix"
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "mate", "Plan it", "PLANGO plan the fix")), text("spawned"),
		}},
		{Name: "mate", Match: `^<teammate-message teammate_id="team-lead" summary="Plan it">`, Steps: []fake.ScriptStep{
			calls(exitPlanCall("p1", plan)), text("submitted"),
		}},
		{Name: "mateok", Match: `^<teammate-message teammate_id="team-lead">\n\[Plan Approved\]`, Steps: []fake.ScriptStep{text("implementing")}},
		{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.setMode(sid, "plan")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	kids := h.children(sid)
	if len(kids) != 1 {
		t.Fatalf("children %v", kids)
	}
	mate := kids[0]

	// The tool result: Claude Code's text, with the plan file and the
	// request id.
	r := h.req("mate", 1)
	res := strings.TrimSpace(lastToolResult(r))
	id := planRequestIDRe.FindString(res)
	if !strings.HasPrefix(res, "Your plan has been submitted to the team lead for approval.\n\nPlan file: ") ||
		!strings.Contains(res, "**Important:** Do NOT proceed until you receive approval. Check your inbox for response.\n\nRequest ID: plan_approval-") || id == "" ||
		!strings.HasSuffix(res, "Request ID: "+id) {
		t.Fatalf("ExitPlanMode result %q", res)
	}
	for _, tl := range r.Tools {
		if tl.Name == "SendMessage" && !strings.HasSuffix(tl.Description, teams.SendProtocolSection) {
			t.Fatalf("SendMessage text lacks the protocol section:\n%s", tl.Description)
		}
	}
	if n := len(h.events(mate, "interaction.requested")); n != 0 {
		t.Fatalf("the teammate's plan opened %d interaction(s)", n)
	}

	// The lead reads the request.
	h.eventually("plan request at the lead", func() bool { return strings.Contains(h.peerText(), `"type":"plan_approval_request"`) })
	all := h.peerText()
	for _, want := range []string{
		`<teammate-message teammate_id="mate">` + "\n" + `{"type":"plan_approval_request","from":"mate","timestamp":"`,
		`"planFilePath":"`, `"planContent":"# Plan\n\n1. Read the code\n2. Write the fix","requestId":"` + id + `"}`,
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("lead deliveries lack %q:\n%s", want, all)
		}
	}

	// The answer: approved, the lead's mode (plan → default), the digest.
	got := h.lastInput("mateok", 0)
	if !strings.Contains(got, "<teammate-message teammate_id=\"team-lead\">\n[Plan Approved] You can now proceed with implementation\n</teammate-message>") {
		t.Fatalf("teammate verdict %q", got)
	}
	if m := h.mode(mate); m != "default" {
		t.Fatalf("teammate mode after approval %q", m)
	}
	if m := h.mode(sid); m != "plan" {
		t.Fatalf("lead mode %q", m)
	}
	// The answer was read from the teammate's mailbox (frame format:
	// internal/teams TestPlanFrames).
	team := teams.Name(sid)
	if box := string(mustRead(t, findFile(t, h.d.Dir, "teams/"+team+"/inboxes/mate.json"))); strings.Contains(box, "plan_approval_response") {
		t.Fatalf("teammate mailbox still holds the answer:\n%s", box)
	}
	cfgRaw, err := os.ReadFile(findFile(t, h.d.Dir, "teams/"+team+"/config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfgRaw), `"planModeRequired": true`) && !strings.Contains(string(cfgRaw), `"planModeRequired":true`) {
		t.Fatalf("team config: %s", cfgRaw)
	}
	if _, waiting := h.d.App.Agents().AwaitingPlanApproval(mate); waiting {
		t.Fatalf("teammate still waits after the approval")
	}
}

// A teammate a person put in plan mode is not approved by the lead's
// side: the lead's model answers through SendMessage. A rejection keeps
// it planning with the feedback, an answer naming another request is a
// rejection that says so, an approval moves it to default; a late
// answer is ignored, and only the lead answers.
func TestAgentTeamsPlanLeadReview(t *testing.T) {
	h := start(t, teamsOn)
	peer := fake.Rule{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"}
	answer := func(reqID string, approve bool, feedback string) fake.ToolCall {
		msg := map[string]any{"type": "plan_approval_response", "request_id": reqID, "approve": approve}
		if feedback != "" {
			msg["feedback"] = feedback
		}
		return messageCall("a-"+reqID, "mate", "", msg)
	}
	script := func(extra ...fake.Rule) {
		rules := []fake.Rule{
			{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
				calls(spawnCall("c1", "mate", "Wait", "HOLD wait for instructions")), text("spawned"),
			}},
			{Name: "nudge", Match: "^nudge$", Steps: []fake.ScriptStep{
				calls(messageCall("n1", "mate", "plan now", "PLANNOW write your plan")), text("nudged"),
			}},
			{Name: "mate", Match: `^<teammate-message teammate_id="team-lead" summary="Wait">`, Steps: []fake.ScriptStep{text("ready")}},
			{Name: "mateplan", Match: `PLANNOW`, Steps: []fake.ScriptStep{calls(exitPlanCall("p1", "plan v1")), text("submitted 1")}},
			{Name: "matemismatch", Match: `\[Plan Rejected\] The team lead's answer did not match`, Steps: []fake.ScriptStep{calls(exitPlanCall("p2", "plan v2")), text("submitted 2")}},
			{Name: "materejected", Match: `\[Plan Rejected\] add tests`, Steps: []fake.ScriptStep{
				calls(exitPlanCall("p3", "plan v3"), answer("x", true, "")), text("submitted 3"),
			}},
			{Name: "mateok", Match: `\[Plan Approved\] go ahead`, Steps: []fake.ScriptStep{text("implementing")}},
		}
		h.d.Fake().SetScript(&fake.Script{Rules: append(append(rules, extra...), peer)})
	}
	script()
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	h.req("mate", 0)
	mate := h.children(sid)[0]
	h.eventually("teammate idle", func() bool { return strings.Contains(h.peerText(), `"type":"idle_notification"`) })
	if !strings.Contains(string(mustRead(t, findFile(t, h.d.Dir, "teams/"+teams.Name(sid)+"/config.json"))), `"planModeRequired": false`) {
		t.Fatalf("a teammate of a lead outside plan mode must not be planModeRequired")
	}

	// A person puts the teammate in plan mode; its plan waits for the
	// lead's model.
	h.setMode(mate, "plan")
	h.waitTurn(sid, h.submitIdle(sid, "nudge"), "COMPLETED")
	requestID := func(n int) string {
		h.t.Helper()
		var ids []string
		h.eventually("plan request", func() bool {
			ids = uniq(planRequestIDRe.FindAllString(h.peerText(), -1))
			return len(ids) >= n
		})
		return ids[n-1]
	}
	id1 := requestID(1)
	if got, waiting := h.d.App.Agents().AwaitingPlanApproval(mate); !waiting || got != id1 {
		t.Fatalf("teammate waits on %q (%v), want %q", got, waiting, id1)
	}
	if m := h.mode(mate); m != "plan" {
		t.Fatalf("teammate mode while waiting %q", m)
	}
	lead := func(prompt string, call fake.ToolCall) string {
		h.t.Helper()
		script(fake.Rule{Name: prompt, Match: "^" + prompt + "$", Steps: []fake.ScriptStep{calls(call), text("answered")}})
		h.waitTurn(sid, h.submitIdle(sid, prompt), "COMPLETED")
		r := h.req(prompt, 1)
		return strings.TrimSpace(lastToolResult(r))
	}

	// An answer that names another request: a rejection that says so.
	if res := lead("wrongid", answer("plan_approval-1@mate@session-00000000", true, "")); !strings.HasPrefix(res, `{"success":true,"message":"Plan approved for mate. They will receive the approval and can proceed with implementation."`) {
		t.Fatalf("approval result %s", res)
	}
	if got := h.lastInput("matemismatch", 0); !strings.Contains(got, "[Plan Rejected] "+teams.PlanMismatch) {
		t.Fatalf("mismatch verdict %q", got)
	}
	id2 := requestID(2)

	// A rejection with feedback.
	if res := lead("reject", answer(id2, false, "add tests")); res != `{"success":true,"message":"Plan rejected for mate with feedback: \"add tests\"","request_id":"`+id2+`"}` {
		t.Fatalf("rejection result %s", res)
	}
	if got := h.lastInput("materejected", 0); !strings.Contains(got, "<teammate-message teammate_id=\"team-lead\">\n[Plan Rejected] add tests\n</teammate-message>") {
		t.Fatalf("rejection verdict %q", got)
	}
	// The teammate resubmits, and cannot answer plans itself.
	r := h.req("materejected", 1)
	results := ""
	for _, m := range r.Messages[len(r.Messages)-2:] {
		results += toolResultText(m) + "\n"
	}
	if !strings.Contains(results, teams.PlanApproveLead) {
		t.Fatalf("a teammate's plan_approval_response: %s", results)
	}
	id3 := requestID(3)
	if m := h.mode(mate); m != "plan" {
		t.Fatalf("teammate mode after a rejection %q", m)
	}

	// The approval, with feedback: the teammate works in default mode.
	lead("approve", answer(id3, true, "go ahead"))
	if got := h.lastInput("mateok", 0); !strings.Contains(got, "[Plan Approved] go ahead") {
		t.Fatalf("approval verdict %q", got)
	}
	if m := h.mode(mate); m != "default" {
		t.Fatalf("teammate mode after approval %q", m)
	}

	// A late answer finds nobody waiting: the teammate gets no turn.
	n := len(h.d.Fake().RequestsFor("mateok")) + len(h.d.Fake().RequestsFor("materejected")) + len(h.d.Fake().RequestsFor("matemismatch"))
	lead("late", answer(id3, false, "too late"))
	h.eventually("late answer read", func() bool {
		return !strings.Contains(string(mustRead(t, findFile(t, h.d.Dir, "teams/"+teams.Name(sid)+"/inboxes/mate.json"))), "too late")
	})
	if got := len(h.d.Fake().RequestsFor("mateok")) + len(h.d.Fake().RequestsFor("materejected")) + len(h.d.Fake().RequestsFor("matemismatch")); got != n {
		t.Fatalf("a stale plan_approval_response started a teammate turn")
	}
}

// A person who moves a waiting teammate out of plan mode ends the wait:
// the teammate is told to continue (Claude Code's text).
func TestAgentTeamsPlanMovedOut(t *testing.T) {
	h := start(t, teamsOn)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "mate", "Plan it", "PLANGO plan the fix")), text("spawned"),
		}},
		{Name: "nudge", Match: "^nudge$", Steps: []fake.ScriptStep{
			calls(messageCall("n1", "mate", "plan now", "PLANNOW write your plan")), text("nudged"),
		}},
		{Name: "mate", Match: `^<teammate-message teammate_id="team-lead" summary="Plan it">`, Steps: []fake.ScriptStep{text("ready")}},
		{Name: "mateplan", Match: `PLANNOW`, Steps: []fake.ScriptStep{calls(exitPlanCall("p1", "the plan")), text("submitted")}},
		{Name: "moved", Match: `^The person moved you out of plan mode\. Continue your work\.$`, Steps: []fake.ScriptStep{text("continuing")}},
		{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	h.req("mate", 0)
	mate := h.children(sid)[0]
	h.eventually("teammate idle", func() bool { return strings.Contains(h.peerText(), `"type":"idle_notification"`) })
	h.setMode(mate, "plan")
	h.waitTurn(sid, h.submitIdle(sid, "nudge"), "COMPLETED")
	h.eventually("teammate waits", func() bool { _, w := h.d.App.Agents().AwaitingPlanApproval(mate); return w })
	h.req("mateplan", 1)
	// The lead's clients are told (feature team_plan_wait).
	waits := func() []map[string]any {
		var out []map[string]any
		for _, e := range h.events(sid, "subagent.plan_approval") {
			out = append(out, payload(e))
		}
		return out
	}
	id, _ := h.d.App.Agents().AwaitingPlanApproval(mate)
	if w := waits(); len(w) != 1 || w[0]["child_session_id"] != mate || w[0]["awaiting"] != true || w[0]["request_id"] != id {
		t.Fatalf("subagent.plan_approval while waiting: %v", w)
	}
	h.setMode(mate, "acceptEdits")
	h.req("moved", 0)
	if _, waiting := h.d.App.Agents().AwaitingPlanApproval(mate); waiting {
		t.Fatalf("teammate still waits")
	}
	if w := waits(); len(w) != 2 || w[1]["awaiting"] != false {
		t.Fatalf("subagent.plan_approval after the wait: %v", w)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
