package interactions_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/interactions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/pkg/client"
)

// L3 tests: questions and plan approval over a real socket.

const questionArgs = `{"questions":[{"question":"Which database?","header":"DB","options":[{"label":"SQLite","description":"embedded"},{"label":"Postgres"}]}]}`

func rpcCode(err error) int {
	var re *client.RPCError
	if errors.As(err, &re) {
		return re.Code
	}
	return 0
}

func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func waitTurn(t *testing.T, d *daemontest.Daemon, sid, turnID, want string) {
	t.Helper()
	waitFor(t, "turn "+want, func() bool {
		tr, err := d.App.TurnGet(context.Background(), sid, turnID)
		return err == nil && tr.Status.String() == want
	})
}

// session creates a session and attaches c with role.
func session(t *testing.T, d *daemontest.Daemon, c *client.Client, role string) string {
	t.Helper()
	ctx := context.Background()
	created, err := c.SessionCreate(ctx, "s", filepath.Join(d.Dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, role); err != nil {
		t.Fatal(err)
	}
	return sid
}

func attach(t *testing.T, c *client.Client, sid, role string) {
	t.Helper()
	if _, err := c.SessionAttach(context.Background(), sid, role); err != nil {
		t.Fatal(err)
	}
}

type envelope struct {
	Type    string         `json:"type"`
	Payload map[string]any `json:"payload"`
}

func replay(t *testing.T, c *client.Client, sid string, types ...string) []envelope {
	t.Helper()
	var out struct {
		Events []envelope `json:"events"`
	}
	if err := c.Do(context.Background(), "events.replay", map[string]any{"session_id": sid, "after": 0, "limit": 1000, "types": types}, &out); err != nil {
		t.Fatal(err)
	}
	return out.Events
}

func pending(t *testing.T, c *client.Client, sid string) *client.Interaction {
	t.Helper()
	var got *client.Interaction
	waitFor(t, "a pending interaction", func() bool {
		list, err := c.InteractionList(context.Background(), client.InteractionListOptions{SessionID: sid, State: client.InteractionPending})
		if err != nil || len(list) == 0 {
			return false
		}
		got = &list[0]
		return true
	})
	return got
}

// toolResult returns the tool result the model received for callID.
func toolResult(t *testing.T, f *fake.Fake, callID string) providers.ToolResultBlock {
	t.Helper()
	for _, req := range f.Requests() {
		for _, m := range req.Messages {
			for _, b := range m.Blocks {
				if r, ok := b.(providers.ToolResultBlock); ok && r.CallID == callID {
					return r
				}
			}
		}
	}
	t.Fatalf("no tool result for %s", callID)
	return providers.ToolResultBlock{}
}

func TestL3QuestionRoundTrip(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	ctl := d.Client(t)
	sid := session(t, d, ctl, "controller")
	obs := d.Client(t)
	attach(t, obs, sid, "observer")
	stranger := d.Client(t)

	tr, err := ctl.TurnSubmitWith(ctx, sid, "pick a database", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, ctl, sid)
	if in.Kind != "question" || in.RequiredRole != "controller" || in.CallID != "c1" || in.TurnID != tr.ID {
		t.Fatalf("interaction = %+v", in)
	}
	qs, err := in.Questions()
	if err != nil || len(qs) != 1 || qs[0].Header != "DB" || len(qs[0].Options) != 2 {
		t.Fatalf("questions = %+v %v", qs, err)
	}
	waitTurn(t, d, sid, tr.ID, "WAITING_FOR_APPROVAL")

	answer := client.QuestionAnswer{Answers: map[string]any{"Which database?": "SQLite"}}
	// Authorization: an observer is denied, an unattached client is
	// unauthorized.
	if _, err := obs.InteractionAnswer(ctx, in.ID, answer, ""); rpcCode(err) != -32004 {
		t.Fatalf("observer answer: %v", err)
	}
	if _, err := stranger.InteractionAnswer(ctx, in.ID, answer, ""); rpcCode(err) != -32000 {
		t.Fatalf("unattached answer: %v", err)
	}
	// Validation: an unknown label is invalid params.
	if _, err := ctl.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Which database?": "Mongo"}}, ""); rpcCode(err) != -32602 {
		t.Fatalf("bad label: %v", err)
	}

	got, err := ctl.InteractionAnswer(ctx, in.ID, answer, "k1")
	if err != nil || got.State != client.InteractionAnswered || got.AnsweredBy != ctl.ClientID() {
		t.Fatalf("answer: %v %+v", err, got)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")

	res := toolResult(t, d.Fake(), "c1")
	if res.IsError || !strings.Contains(res.Content, "Which database?") || !strings.Contains(res.Content, "SQLite") {
		t.Fatalf("tool result = %+v", res)
	}
	// First answer wins; the winner's idempotency key replays.
	if _, err := ctl.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Which database?": "Postgres"}}, ""); !client.IsConflict(err) {
		t.Fatalf("second answer: %v", err)
	}
	if again, err := ctl.InteractionAnswer(ctx, in.ID, answer, "k1"); err != nil || again.ID != in.ID {
		t.Fatalf("idempotent replay: %v", err)
	}

	// Durable events and the turn's waiting window with its reason.
	if n := len(replay(t, ctl, sid, "interaction.requested")); n != 1 {
		t.Fatalf("interaction.requested = %d", n)
	}
	answered := replay(t, ctl, sid, "interaction.answered")
	if len(answered) != 1 || answered[0].Payload["answered_by"] != ctl.ClientID() {
		t.Fatalf("interaction.answered = %+v", answered)
	}
	var reasons []string
	for _, e := range replay(t, ctl, sid, "turn.status_changed") {
		if r, _ := e.Payload["reason"].(string); r == "question" {
			reasons = append(reasons, e.Payload["from"].(string)+">"+e.Payload["to"].(string))
		}
	}
	if strings.Join(reasons, ",") != "RUNNING>WAITING_FOR_APPROVAL,WAITING_FOR_APPROVAL>RUNNING" {
		t.Fatalf("status changes = %v", reasons)
	}
	// The transcript renders from the question item alone.
	var hist struct {
		Items []struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		} `json:"items"`
	}
	if err := ctl.Do(ctx, "conversation.history", map[string]any{"session_id": sid}, &hist); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range hist.Items {
		if it.Type == "question" {
			var c map[string]any
			_ = json.Unmarshal(it.Content, &c)
			found = c["state"] == "ANSWERED" && c["interaction_id"] == in.ID && c["answer"] != nil && c["questions"] != nil
		}
	}
	if !found {
		t.Fatalf("no answered question item in history")
	}
}

func TestL3FirstAnswerWins(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	a := d.Client(t)
	sid := session(t, d, a, "controller")
	b := d.Client(t)
	attach(t, b, sid, "controller")
	tr, err := a.TurnSubmitWith(ctx, sid, "q", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, a, sid)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, c := range []*client.Client{a, b} {
		wg.Add(1)
		go func(i int, c *client.Client, label string) {
			defer wg.Done()
			_, errs[i] = c.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Which database?": label}}, "")
		}(i, c, []string{"SQLite", "Postgres"}[i])
	}
	wg.Wait()
	ok, conflicts := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case client.IsConflict(err):
			conflicts++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatalf("ok=%d conflicts=%d", ok, conflicts)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	if n := len(replay(t, a, sid, "interaction.answered")); n != 1 {
		t.Fatalf("answered events = %d", n)
	}
}

func TestL3QuestionDeclineAndTurnCancel(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)},
		fake.ToolCallStep{CallID: "c2", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)},
	)
	c := d.Client(t)
	sid := session(t, d, c, "controller")

	// Decline (Esc), as Claude Code 2.1.346: the call is rejected with
	// Claude Code's text and the turn ends there, with no further model
	// request (05-hooks).
	tr, err := c.TurnSubmitWith(ctx, sid, "q", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, c, sid)
	got, err := c.InteractionCancel(ctx, in.ID, "")
	if err != nil || got.State != client.InteractionCancelled || got.Note != "declined by user" {
		t.Fatalf("cancel: %v %+v", err, got)
	}
	waitTurn(t, d, sid, tr.ID, "CANCELLED")
	if n := len(d.Fake().Requests()); n != 1 {
		t.Fatalf("model requests after Esc on the question = %d, want 1 (the turn is interrupted)", n)
	}

	// turn.cancel while waiting cancels the interaction durably.
	tr2, err := c.TurnSubmitWith(ctx, sid, "q2", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in2 := pending(t, c, sid)
	if res := toolResult(t, d.Fake(), "c1"); !res.IsError || res.Content != tools.UserRejected {
		t.Fatalf("declined result = %+v", res)
	}
	if !strings.Contains(fmt.Sprint(d.Fake().Requests()[1].Messages), strings.TrimSpace(tools.InterruptedForToolUse)) {
		t.Fatal("no interruption notice after the rejected question")
	}
	if _, err := c.TurnCancel(ctx, sid, tr2.ID); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr2.ID, "CANCELLED")
	waitFor(t, "interaction cancelled", func() bool {
		cur, err := c.InteractionGet(ctx, in2.ID)
		return err == nil && cur.State == client.InteractionCancelled && cur.Note == "requesting execution cancelled"
	})
}

// TestL3QuestionChatAboutThis (05-hooks; Claude Code 2.1.337's
// "Chat about this" row): interaction.cancel with reason "chat about
// this" rejects the call with the user's wish to clarify, and the turn
// goes on.
func TestL3QuestionChatAboutThis(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)},
		fake.TextStep{Chunks: []string{"what would you like to clarify?"}},
	)
	c := d.Client(t)
	sid := session(t, d, c, "controller")
	tr, err := c.TurnSubmitWith(ctx, sid, "q", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, c, sid)
	if _, err := c.InteractionCancel(ctx, in.ID, interactions.ReasonChatAboutThis); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	res := toolResult(t, d.Fake(), "c1")
	want := "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). To tell you how to proceed, the user said:\n" +
		"The user wants to clarify these questions.\n" +
		"    This means they may have additional information, context or questions for you.\n" +
		"    Take their response into account and then reformulate the questions if appropriate.\n" +
		"    Start by asking them what they would like to clarify.\n\n" +
		"    Questions asked:\n- \""
	if !res.IsError || !strings.HasPrefix(res.Content, want) || !strings.HasSuffix(res.Content, "\"\n  (No answer provided)") {
		t.Fatalf("chat-about-this result:\n%s", res.Content)
	}
	if n := len(d.Fake().Requests()); n != 2 {
		t.Fatalf("model requests = %d, want 2 (the turn goes on)", n)
	}
}

func TestL3QuestionSurvivesRestartAsCancelled(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)})
	c := d.Client(t, client.Options{ClientID: "tui-1"})
	sid := session(t, d, c, "controller")
	tr, err := c.TurnSubmitWith(ctx, sid, "q", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, c, sid)
	waitTurn(t, d, sid, tr.ID, "WAITING_FOR_APPROVAL")

	d.Restart(t)
	c2 := d.Client(t, client.Options{ClientID: "tui-1"})
	cur, err := c2.InteractionGet(ctx, in.ID)
	if err != nil || cur.State != client.InteractionCancelled || cur.Note != "daemon restart" {
		t.Fatalf("after restart: %v %+v", err, cur)
	}
	waitTurn(t, d, sid, tr.ID, "INTERRUPTED")
	attach(t, c2, sid, "controller")
	if _, err := c2.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Which database?": "SQLite"}}, ""); !client.IsConflict(err) {
		t.Fatalf("answer after restart: %v", err)
	}
	// No hang: the session accepts a new turn.
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"fresh"}})
	tr2, err := c2.TurnSubmitWith(ctx, sid, "again", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr2.ID, "COMPLETED")
	if n := len(replay(t, c2, sid, "interaction.cancelled")); n != 1 {
		t.Fatalf("interaction.cancelled events = %d", n)
	}
}

func TestL3QuestionTimeoutExpires(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.InteractionTimeout = config.Duration(300 * time.Millisecond)
	}})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	c := d.Client(t)
	sid := session(t, d, c, "controller")
	tr, err := c.TurnSubmitWith(ctx, sid, "q", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	list, err := c.InteractionList(ctx, client.InteractionListOptions{SessionID: sid})
	if err != nil || len(list) != 1 || list[0].State != client.InteractionExpired || list[0].ExpiresAt == nil {
		t.Fatalf("interactions = %v %+v", err, list)
	}
	if res := toolResult(t, d.Fake(), "c1"); !res.IsError || !strings.Contains(res.Content, "Nobody answered") {
		t.Fatalf("expired result = %+v", res)
	}
}

func TestL3PlanApprovalRoundTrip(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	const plan = "# Plan\n1. Write notes.txt"
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: json.RawMessage(`{"path":"notes.txt","content":"x"}`)},
		fake.TextStep{Chunks: []string{"planning"}},
		fake.ToolCallStep{CallID: "p1", Tool: "ExitPlanMode", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"implementing"}},
	)
	ctl := d.Client(t)
	sid := session(t, d, ctl, "controller")
	apr := d.Client(t)
	attach(t, apr, sid, "approver")
	if _, err := ctl.SessionConfigure(ctx, sid, client.ConfigureOptions{PermissionMode: client.String(client.ModePlan)}); err != nil {
		t.Fatal(err)
	}
	// The user is shown the plan file (Claude Code 2.1.352, D352-34):
	// the first turn plans, the plan file is written, the next turn
	// asks for the approval.
	first, err := ctl.TurnSubmitWith(ctx, sid, "plan the notes", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, first.ID, "COMPLETED")
	if _, err := ctl.PlanUpdate(ctx, sid, plan); err != nil {
		t.Fatal(err)
	}
	tr, err := ctl.TurnSubmitWith(ctx, sid, "show it", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, ctl, sid)
	if in.Kind != "plan" || in.RequiredRole != "approver" {
		t.Fatalf("interaction = %+v", in)
	}
	pp, err := in.Plan()
	// PROMPT-20: the plan file is named as Claude Code names it: the
	// prompt's first words, then a random adjective and noun.
	if err != nil || pp.Plan != plan || !regexp.MustCompile(`/plans/plan-the-notes-[a-z]+-[a-z]+\.md$`).MatchString(pp.PlanPath) {
		t.Fatalf("plan payload = %+v %v", pp, err)
	}

	// Plan mode: the write was denied, in Claude Code 2.1.358's words,
	// without an approval, the system prompt carried the plan-mode
	// section, and ExitPlanMode was offered.
	if res := toolResult(t, d.Fake(), "w1"); !res.IsError || !strings.HasPrefix(res.Content, "Cannot write to ") || !strings.HasSuffix(res.Content, " while in plan mode.") {
		t.Fatalf("write in plan mode = %+v", res)
	}
	if list, _ := ctl.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid}); len(list) != 0 {
		t.Fatalf("plan mode asked instead of denying: %+v", list)
	}
	reqs := d.Fake().Requests()
	if txt := messagesText(reqs[0]); !strings.Contains(txt, "Plan mode is active") {
		t.Fatalf("request lacks the plan-mode reminder: %q", txt)
	}
	offered := false
	for _, td := range reqs[0].Tools {
		offered = offered || td.Name == "ExitPlanMode"
	}
	if !offered {
		t.Fatal("ExitPlanMode not offered in plan mode")
	}

	// The plan file: read, edit (controller), then decide (approver).
	pf, err := ctl.PlanGet(ctx, sid)
	if err != nil || !pf.Exists || pf.Content != plan {
		t.Fatalf("plan.get: %v %+v", err, pf)
	}
	edited := plan + "\n2. Review notes.txt"
	if _, err := ctl.PlanUpdate(ctx, sid, edited); err != nil {
		t.Fatal(err)
	}
	decision := client.PlanDecision{Approved: true, NextMode: client.ModeAcceptEdits}
	if _, err := ctl.InteractionAnswer(ctx, in.ID, decision, ""); rpcCode(err) != -32004 {
		t.Fatalf("controller decided a plan: %v", err)
	}
	if _, err := apr.InteractionAnswer(ctx, in.ID, client.PlanDecision{Approved: false, NextMode: client.ModeAcceptEdits}, ""); rpcCode(err) != -32602 {
		t.Fatalf("next_mode without approval: %v", err)
	}
	got, err := apr.InteractionAnswer(ctx, in.ID, decision, "")
	if err != nil || got.State != client.InteractionAnswered {
		t.Fatalf("approve plan: %v %+v", err, got)
	}
	// The mode switch is committed with the answer.
	sess, err := ctl.SessionGet(ctx, sid)
	if err != nil || sess.Config["permission_mode"] != client.ModeAcceptEdits {
		t.Fatalf("mode after approval: %v %+v", err, sess)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	res := toolResult(t, d.Fake(), "p1")
	if res.IsError || !strings.Contains(res.Content, "2. Review notes.txt") || !strings.Contains(res.Content, "## Approved Plan (edited by user):") {
		t.Fatalf("plan result = %+v", res)
	}
	changes := replay(t, ctl, sid, "session.config_changed")
	last := changes[len(changes)-1]
	if ch, _ := last.Payload["changed"].(map[string]any); ch["permission_mode"] != client.ModeAcceptEdits || last.Payload["by"] != apr.ClientID() {
		t.Fatalf("config_changed = %+v", last)
	}
	if n := len(replay(t, ctl, sid, "plan.updated")); n != 2 {
		t.Fatalf("plan.updated = %d", n)
	}
}

func TestL3PlanRejectionKeepsPlanMode(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "p1", Tool: "ExitPlanMode", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"revising"}},
	)
	c := d.Client(t)
	sid := session(t, d, c, "approver")
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{PermissionMode: client.String(client.ModePlan)}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PlanUpdate(ctx, sid, "# Plan"); err != nil {
		t.Fatal(err)
	}
	tr, err := c.TurnSubmitWith(ctx, sid, "plan", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, c, sid)
	if _, err := c.InteractionAnswer(ctx, in.ID, client.PlanDecision{Approved: false, Feedback: "add tests"}, ""); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	res := toolResult(t, d.Fake(), "p1")
	if !res.IsError || !strings.HasPrefix(res.Content, "The user doesn't want to proceed with this tool use.") || !strings.HasSuffix(res.Content, "the user said:\nadd tests") {
		t.Fatalf("rejection result = %+v", res)
	}
	if sess, _ := c.SessionGet(ctx, sid); sess.Config["permission_mode"] != client.ModePlan {
		t.Fatalf("mode after rejection = %q", sess.Config["permission_mode"])
	}
}

// TestL3PlanFileWrittenInPlanMode: as in Claude Code 2.1.337, the model
// writes its plan to the session's plan file with Write (the one write
// plan mode allows, without asking) and calls ExitPlanMode with no plan;
// the approval card carries the file's content.
func TestL3PlanFileWrittenInPlanMode(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	sid := session(t, d, c, "approver")
	// A prompt before plan mode names nothing (Claude Code 2.1.354, live,
	// captures/cc-2.1.354/told/zbq).
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hello"}})
	early, err := c.TurnSubmitWith(ctx, sid, "Something else entirely first", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, early.ID, "COMPLETED")
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{PermissionMode: client.String(client.ModePlan)}); err != nil {
		t.Fatal(err)
	}
	// Before the first prompt no name is drawn (a client asking early,
	// as the terminal UI does in plan mode, gets the session's own
	// name): Claude Code seeds the name with the prompt that plans.
	cur, err := c.PlanGet(ctx, sid)
	if err != nil || filepath.Base(cur.Path) != sid+".md" {
		t.Fatalf("plan path before a prompt = %q %v", cur.Path, err)
	}
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"thinking"}})
	first, err := c.TurnSubmitWith(ctx, sid, "Plan the notes app", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, first.ID, "COMPLETED")
	if cur, err = c.PlanGet(ctx, sid); err != nil {
		t.Fatal(err)
	}
	planPath := cur.Path
	// The first four words of the prompt, then an adjective and a noun.
	if !regexp.MustCompile(`/plans/plan-the-notes-app-[a-z]+-[a-z]+\.md$`).MatchString(planPath) {
		t.Fatalf("plan path %s", planPath)
	}
	write, _ := json.Marshal(map[string]string{"file_path": planPath, "content": "# Plan\n1. Do it"})
	other, _ := json.Marshal(map[string]string{"file_path": filepath.Join(d.Dir, "other.md"), "content": "x"})
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: write},
		fake.ToolCallStep{CallID: "w2", Tool: "Write", Args: other},
		fake.ToolCallStep{CallID: "p1", Tool: "ExitPlanMode", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	tr, err := c.TurnSubmitWith(ctx, sid, "plan", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, c, sid)
	pp, err := in.Plan()
	if err != nil || pp.Plan != "# Plan\n1. Do it" || pp.PlanPath != planPath {
		t.Fatalf("plan payload = %+v %v", pp, err)
	}
	if _, err := c.InteractionAnswer(ctx, in.ID, client.PlanDecision{Approved: true, NextMode: client.ModeDefault}, ""); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	if res := toolResult(t, d.Fake(), "w1"); res.IsError {
		t.Fatalf("plan file write = %+v", res)
	}
	if res := toolResult(t, d.Fake(), "w2"); !res.IsError {
		t.Fatalf("other write in plan mode = %+v", res)
	}
	want := "User has approved your plan. You can now start coding. Start with updating your todo list if applicable\nYour plan has been saved to: " + planPath +
		"\nYou can refer back to it if needed during implementation.\n## Approved Plan:\n# Plan\n1. Do it"
	if res := toolResult(t, d.Fake(), "p1"); res.IsError || res.Content != want {
		t.Fatalf("plan result = %+v", res)
	}
	sys := messagesText(d.Fake().Requests()[1])
	if !strings.Contains(sys, "No plan file exists yet. You should create your plan at "+planPath+" using the Write tool.") {
		t.Fatalf("plan-mode section lacks the plan file: %q", sys)
	}
}

func TestL3ExitPlanModeOutsidePlanMode(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "p1", Tool: "ExitPlanMode", Args: json.RawMessage(`{"plan":"# Plan"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	c := d.Client(t)
	sid := session(t, d, c, "controller")
	tr, err := c.TurnSubmitWith(ctx, sid, "go", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	// The loop refuses a tool that was not offered; the tool itself
	// also refuses outside plan mode.
	if res := toolResult(t, d.Fake(), "p1"); !res.IsError || !strings.HasPrefix(res.Content, "You are not in plan mode.") {
		t.Fatalf("result = %+v", res)
	}
	// Without tool search nothing is deferred, and it is declared in full
	// outside plan mode too (Claude Code 2.1.354, live, zsys_nosearch).
	if !slices.ContainsFunc(d.Fake().Requests()[0].Tools, func(td providers.ToolDef) bool { return td.Name == "ExitPlanMode" }) {
		t.Fatal("ExitPlanMode not offered outside plan mode")
	}
	if list, _ := c.InteractionList(ctx, client.InteractionListOptions{SessionID: sid}); len(list) != 0 {
		t.Fatalf("interactions = %+v", list)
	}
}

// session.delete removes the session's interactions and session grants
// (workspace grants outlive it).
func TestL3SessionDeleteRemovesInteractionsAndGrants(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	c := d.Client(t)
	sid := session(t, d, c, "admin")
	tr, err := c.TurnSubmitWith(ctx, sid, "q", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, c, sid)
	if _, err := c.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Which database?": "SQLite"}}, ""); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	sessRule, err := c.PermissionRuleAdd(ctx, sid, client.ScopeSession, client.RuleSpec{ToolPattern: "Read"}, "deny")
	if err != nil {
		t.Fatal(err)
	}
	wsRule, err := c.PermissionRuleAdd(ctx, sid, client.ScopeWorkspace, client.RuleSpec{ToolPattern: "Write", ResourcePattern: "docs/*"}, "allow")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, "session.archive", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, "session.delete", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.InteractionGet(ctx, in.ID); !client.IsNotFound(err) {
		t.Fatalf("interaction after delete: %v", err)
	}
	sid2 := session(t, d, c, "approver")
	rules, err := c.PermissionRules(ctx, sid2)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range rules.Rules {
		ids = append(ids, r.ID)
	}
	joined := strings.Join(ids, ",")
	if strings.Contains(joined, sessRule.ID) || !strings.Contains(joined, wsRule.ID) {
		t.Fatalf("rules after delete = %v (session rule %s, workspace rule %s)", ids, sessRule.ID, wsRule.ID)
	}
	var n int
	if err := d.App.DB().SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM permission_grants WHERE session_id=?`, sid).Scan(&n); err != nil || n != 0 {
		t.Fatalf("session grants left: %d %v", n, err)
	}
}

// EnterPlanMode asks the user, then switches the session to plan mode
// with Claude Code's result; the tool is hidden once in plan mode, and
// ExitPlanMode outside it refuses with Claude Code's text (TOOL-36,
// TOOL-37).
func TestL3EnterPlanMode(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "x1", Tool: "ExitPlanMode", Args: json.RawMessage(`{"plan":"# Plan"}`)},
		fake.ToolCallStep{CallID: "e1", Tool: "EnterPlanMode", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"planning"}},
	)
	c := d.Client(t)
	sid := session(t, d, c, "controller")
	apr := d.Client(t)
	attach(t, apr, sid, "approver")
	tr, err := c.TurnSubmitWith(ctx, sid, "plan it", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var a client.Approval
	waitFor(t, "the EnterPlanMode approval", func() bool {
		list, err := c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid, State: "PENDING"})
		if err != nil || len(list) == 0 {
			return false
		}
		a = list[0]
		return true
	})
	if a.Tool != "EnterPlanMode" || a.Title != "Enter plan mode" || len(a.GrantOptions) != 1 {
		t.Fatalf("approval = %+v", a)
	}
	if _, err := apr.PermissionApprove(ctx, a.ID, client.ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	if res := toolResult(t, d.Fake(), "x1"); !res.IsError || !strings.HasPrefix(res.Content, "You are not in plan mode. To enter plan mode, call the EnterPlanMode tool first.") {
		t.Fatalf("ExitPlanMode outside plan mode = %+v", res)
	}
	if res := toolResult(t, d.Fake(), "e1"); res.IsError || !strings.HasPrefix(res.Content, "Entered plan mode. You should now focus on exploring the codebase") {
		t.Fatalf("EnterPlanMode = %+v", res)
	}
	sess, err := c.SessionGet(ctx, sid)
	if err != nil || sess.Config["permission_mode"] != client.ModePlan {
		t.Fatalf("mode = %v %+v", err, sess.Config)
	}
	offered := func(i int, name string) bool {
		for _, td := range d.Fake().Requests()[i].Tools {
			if td.Name == name {
				return true
			}
		}
		return false
	}
	reqs := d.Fake().Requests()
	if !offered(0, "EnterPlanMode") || !offered(0, "ExitPlanMode") {
		t.Fatal("tools offered outside plan mode")
	}
	// A terminal session keeps EnterPlanMode there (2.1.354, live).
	if last := len(reqs) - 1; !offered(last, "EnterPlanMode") || !offered(last, "ExitPlanMode") {
		t.Fatal("tools offered in plan mode")
	}
}

// TOOL-78: with tools.ask_user_question.extended, a text and a number
// question round-trip; without it, extended input is refused.
func TestL3ExtendedQuestions(t *testing.T) {
	const args = `{"title":"Before I start","questions":[{"question":"Project name?","header":"Name","kind":"text"},{"question":"How many?","header":"Count","kind":"number","min":1,"max":5}]}`
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { c.Tools.AskUserQuestion.Extended = true }})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(args)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	ctl := d.Client(t)
	sid := session(t, d, ctl, "controller")
	tr, err := ctl.TurnSubmitWith(ctx, sid, "start", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, ctl, sid)
	if _, err := ctl.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Project name?": "calc", "How many?": "9"}}, ""); rpcCode(err) != -32602 {
		t.Fatalf("out of range: %v", err)
	}
	if _, err := ctl.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Project name?": map[string]any{"other": "calc"}, "How many?": "3"}}, ""); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	if res := toolResult(t, d.Fake(), "c1"); res.IsError || !strings.Contains(res.Content, `"Project name?"="calc", "How many?"="3"`) {
		t.Fatalf("tool result = %+v", res)
	}

	off := daemontest.Start(t, daemontest.Options{})
	off.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(args)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	c2 := off.Client(t)
	sid2 := session(t, off, c2, "controller")
	tr2, err := c2.TurnSubmitWith(ctx, sid2, "start", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, off, sid2, tr2.ID, "COMPLETED")
	if res := toolResult(t, off.Fake(), "c1"); !res.IsError || !strings.Contains(res.Content, "InputValidationError: AskUserQuestion failed") {
		t.Fatalf("extended input without the setting: %+v", res)
	}
}

// TOOL-80: a client whose question dialog continued by itself answers
// with afk_timeout_ms and what was selected so far; the model reads
// Claude Code's "No response after Ns" text and the turn goes on. The
// interaction is ANSWERED (a client resolved it), not EXPIRED.
func TestL3QuestionAFKTimeoutAnswer(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	const two = `{"questions":[{"question":"Which database?","header":"DB","options":[{"label":"SQLite"},{"label":"Postgres"}]},{"question":"Which cache?","header":"Cache","options":[{"label":"Redis"},{"label":"None"}]}]}`
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(two)},
		fake.ToolCallStep{CallID: "c2", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	c := d.Client(t)
	sid := session(t, d, c, "controller")
	tr, err := c.TurnSubmitWith(ctx, sid, "q", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, c, sid)
	// Without the marker a partial answer is refused.
	if _, err := c.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Which database?": "Postgres"}}, ""); rpcCode(err) != -32602 {
		t.Fatalf("partial answer without afk_timeout_ms: %v", err)
	}
	got, err := c.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Which database?": "Postgres"}, AFKTimeoutMs: 60000}, "")
	if err != nil || got.State != client.InteractionAnswered {
		t.Fatalf("afk answer: %v %+v", err, got)
	}
	if !strings.Contains(string(got.Answer), `"afk_timeout_ms":60000`) {
		t.Fatalf("stored answer = %s", got.Answer)
	}
	var second *client.Interaction
	waitFor(t, "the second question", func() bool {
		list, err := c.InteractionList(ctx, client.InteractionListOptions{SessionID: sid, State: client.InteractionPending})
		if err != nil || len(list) == 0 {
			return false
		}
		second = &list[0]
		return true
	})
	if _, err := c.InteractionAnswer(ctx, second.ID, client.QuestionAnswer{AFKTimeoutMs: 300000}, ""); err != nil {
		t.Fatalf("empty afk answer: %v", err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	const tail = " — the user may be away from keyboard. Proceed using your best judgment based on the context so far; you can re-ask this question later if it's still relevant."
	res := toolResult(t, d.Fake(), "c1")
	if want := "No response after 60s" + tail + "\n\n" + `Before going idle the user had selected: "Which database?"="Postgres".`; res.IsError || res.Content != want {
		t.Fatalf("partial result = %+v\nwant %q", res, want)
	}
	if res := toolResult(t, d.Fake(), "c2"); res.IsError || res.Content != "No response after 300s"+tail {
		t.Fatalf("empty result = %+v", res)
	}
	evs := replay(t, c, sid, "interaction.answered")
	if len(evs) != 2 {
		t.Fatalf("interaction.answered events = %d", len(evs))
	}
}

// PERM-27: a plan may be approved into the auto mode where it is
// available (payload auto_mode, next_mode "auto"); where auto mode is
// turned off the payload does not offer it and the answer is refused.
func TestL3PlanApprovalIntoAutoMode(t *testing.T) {
	for _, off := range []bool{false, true} {
		d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
			c.Permissions.DisableAutoMode = off
		}})
		ctx := context.Background()
		d.Fake().SetSteps(
			fake.ToolCallStep{CallID: "p1", Tool: "ExitPlanMode", Args: json.RawMessage(`{}`)},
			fake.TextStep{Chunks: []string{"implementing"}},
		)
		c := d.Client(t)
		sid := session(t, d, c, "approver")
		if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{PermissionMode: client.String(client.ModePlan)}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.PlanUpdate(ctx, sid, "# Plan"); err != nil {
			t.Fatal(err)
		}
		tr, err := c.TurnSubmitWith(ctx, sid, "plan", client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		in := pending(t, c, sid)
		pp, err := in.Plan()
		if err != nil || pp.AutoMode == off {
			t.Fatalf("disabled=%v: plan payload = %+v %v", off, pp, err)
		}
		_, err = c.InteractionAnswer(ctx, in.ID, client.PlanDecision{Approved: true, NextMode: client.ModeAuto}, "")
		if off {
			if rpcCode(err) != -32602 {
				t.Fatalf("auto mode off: next_mode auto answered: %v", err)
			}
			if _, err := c.InteractionAnswer(ctx, in.ID, client.PlanDecision{Approved: true}, ""); err != nil {
				t.Fatal(err)
			}
		} else if err != nil {
			t.Fatalf("approve into auto: %v", err)
		}
		want := client.ModeAuto
		if off {
			want = client.ModeDefault
		}
		if sess, err := c.SessionGet(ctx, sid); err != nil || sess.Config["permission_mode"] != want {
			t.Fatalf("disabled=%v: mode after approval: %v %+v", off, err, sess)
		}
		waitTurn(t, d, sid, tr.ID, "COMPLETED")
	}
}

// messagesText joins the texts of a request's messages.
func messagesText(req providers.Request) string {
	var b strings.Builder
	for _, m := range req.Messages {
		for _, blk := range m.Blocks {
			if tb, ok := blk.(providers.TextBlock); ok {
				b.WriteString(tb.Text + "\n")
			}
		}
	}
	return b.String()
}

// PROMPT: the plan-mode reminders come as Claude Code's do: the full one
// when planning starts, the short one five user prompts later, the exit
// text after plan mode ends, and the re-entry text when planning starts
// again with a plan file.
func TestL3PlanModeReminderCadence(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	ctl := d.Client(t)
	sid := session(t, d, ctl, "controller")
	mode := func(m string) {
		if _, err := ctl.SessionConfigure(ctx, sid, client.ConfigureOptions{PermissionMode: client.String(m)}); err != nil {
			t.Fatal(err)
		}
	}
	turn := func(text string) string {
		d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
		tr, err := ctl.TurnSubmitWith(ctx, sid, text, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		waitTurn(t, d, sid, tr.ID, "COMPLETED")
		reqs := d.Fake().Requests()
		last := reqs[len(reqs)-1]
		// The newest user message: what this turn added.
		m := last.Messages[len(last.Messages)-1]
		var b strings.Builder
		for _, blk := range m.Blocks {
			if tb, ok := blk.(providers.TextBlock); ok {
				b.WriteString(tb.Text + "\n")
			}
		}
		return b.String()
	}
	mode(client.ModePlan)
	if got := turn("p1"); !strings.Contains(got, "## Plan Workflow") {
		t.Fatalf("turn 1 lacks the full reminder: %q", got)
	}
	for i := 2; i <= 5; i++ {
		if got := turn("p"); strings.Contains(got, "Plan mode") {
			t.Fatalf("turn %d repeats the reminder: %q", i, got)
		}
	}
	if got := turn("p6"); !strings.Contains(got, "Plan mode still active (see full instructions earlier in conversation).") {
		t.Fatalf("turn 6 lacks the sparse reminder: %q", got)
	}
	mode(client.ModeDefault)
	if got := turn("go"); !strings.Contains(got, "## Exited Plan Mode\n\nYou have exited plan mode.") {
		t.Fatalf("no exit text: %q", got)
	}
	if got := turn("again"); strings.Contains(got, "Plan Mode") {
		t.Fatalf("exit text repeated: %q", got)
	}
}

// PROMPT-20: an approved plan names the session as Claude Code does
// (rename_generate_name over the plan's first 1000 characters), over its
// generated title but not over a user's name.
func TestL3PlanApprovalNamesSession(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { on := true; c.Agents.AutoName = &on }})
	ctx := context.Background()
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{MatchSystem: "kebab-case name", Steps: []fake.ScriptStep{{Text: []string{`{"name":"fix-calc-add"}`}}}, Then: "repeat_last"},
		{MatchSystem: "You are naming a coding session", Steps: []fake.ScriptStep{{Text: []string{`{"title":"Calc add bug"}`}}}, Then: "repeat_last"},
		{Match: "plan the calc fix", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "p1", Name: "ExitPlanMode", Args: json.RawMessage(`{}`)}}},
			{Text: []string{"implementing"}},
		}},
	}})
	c := d.Client(t)
	sid := session(t, d, c, "approver")
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{PermissionMode: client.String(client.ModePlan)}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PlanUpdate(ctx, sid, "Context: add returns a - b.\nPlan: return a + b."); err != nil {
		t.Fatal(err)
	}
	tr, err := c.TurnSubmitWith(ctx, sid, "plan the calc fix please", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, c, sid)
	if _, err := c.InteractionAnswer(ctx, in.ID, client.PlanDecision{Approved: true, NextMode: client.ModeDefault}, ""); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	deadline := time.Now().Add(10 * time.Second)
	for {
		s, err := c.SessionGet(ctx, sid)
		if err == nil && s.Name == "fix-calc-add" && s.Metadata["name_source"] == "auto" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session not named from its plan: %+v %v", s, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var req *providers.Request
	for _, r := range d.Fake().Requests() {
		if r.System == ccprompt.SessionNameSystem {
			req = &r
		}
	}
	if req == nil || messagesText(*req) != ccprompt.SessionNameUser("Context: add returns a - b.\nPlan: return a + b.")+"\n" || string(req.OutputSchema) != ccprompt.SessionNameSchema {
		t.Fatalf("name request = %+v", req)
	}
}

// Images pasted into the question dialog (feature question_images) go to
// the model after the answer's text, as Claude Code's contentBlocks;
// clients see their count only.
func TestL3QuestionAnswerImages(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(questionArgs)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	c := d.Client(t)
	caps, err := c.Capabilities(ctx)
	if err != nil || !slices.Contains(caps.Features, "question_images") {
		t.Fatalf("question_images not advertised: %v", err)
	}
	sid := session(t, d, c, "controller")
	tr, err := c.TurnSubmitWith(ctx, sid, "q", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := pending(t, c, sid)
	bad := client.QuestionAnswer{Answers: map[string]any{"Which database?": "SQLite"},
		Images: []map[string]any{{"type": "image", "media_type": "image/png", "data": "not base64!"}}}
	if _, err := c.InteractionAnswer(ctx, in.ID, bad, ""); rpcCode(err) != -32602 {
		t.Fatalf("bad image: %v", err)
	}
	png := base64.StdEncoding.EncodeToString(tinyPNG(t))
	got, err := c.InteractionAnswer(ctx, in.ID, client.QuestionAnswer{Answers: map[string]any{"Which database?": client.OtherAnswer{Other: "see the picture"}},
		Images: []map[string]any{{"type": "image", "media_type": "image/png", "data": png}}}, "")
	if err != nil || got.State != client.InteractionAnswered {
		t.Fatalf("answer: %v %+v", err, got)
	}
	if strings.Contains(string(got.Answer), png) || !strings.Contains(string(got.Answer), `"image_count":1`) {
		t.Fatalf("clients see the image data: %s", got.Answer)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	res := toolResult(t, d.Fake(), "c1")
	if len(res.Parts) != 2 || res.Parts[0].Type != "text" || !strings.Contains(res.Parts[0].Text, "see the picture") ||
		res.Parts[1].Type != "image" || res.Parts[1].MediaType != "image/png" || res.Parts[1].Data == "" {
		t.Fatalf("tool result parts = %+v", res.Parts)
	}
}

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// D352-34 (Claude Code 2.1.352; live on 2.1.353): ExitPlanMode with a
// plan in its input and no plan file is refused with Claude Code's
// text and opens no approval; with no input it opens the approval.
func TestL3ExitPlanModeWithoutPlanFile(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "p1", Tool: "ExitPlanMode", Args: json.RawMessage(`{"plan":"# Plan\n1. do it"}`)},
		fake.ToolCallStep{CallID: "p2", Tool: "ExitPlanMode", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	c := d.Client(t)
	sid := session(t, d, c, "approver")
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{PermissionMode: client.String(client.ModePlan)}); err != nil {
		t.Fatal(err)
	}
	tr, err := c.TurnSubmitWith(ctx, sid, "plan it", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// The first interaction is the second call's: the first call asked
	// nobody.
	in := pending(t, c, sid)
	pp, err := in.Plan()
	if err != nil || pp.Plan != "" {
		t.Fatalf("plan payload = %+v %v", pp, err)
	}
	pf, err := c.PlanGet(ctx, sid)
	if err != nil || pf.Exists {
		t.Fatalf("the plan of the input was saved: %+v %v", pf, err)
	}
	res := toolResult(t, d.Fake(), "p1")
	want := "<tool_use_error>The user was not shown your plan: this tool shows them the plan file, not a plan in its input, and there is no file at " + pf.Path +
		". Write the whole plan to that file, then call this tool again. If you can't write files, give the plan in your reply, then call this tool with no input.</tool_use_error>"
	if !res.IsError || res.Content != want {
		t.Fatalf("result:\n got %q\nwant %q", res.Content, want)
	}
	if _, err := c.InteractionAnswer(ctx, in.ID, client.PlanDecision{Approved: false, Feedback: "write it to the file"}, ""); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
}

func manyQuestions(n int) string {
	var qs []string
	for i := 0; i < n; i++ {
		qs = append(qs, fmt.Sprintf(`{"question":"Question %d?","header":"Q%d","multiSelect":false,"options":[{"label":"A","description":"a"},{"label":"B","description":"b"}]}`, i, i))
	}
	return `{"questions":[` + strings.Join(qs, ",") + `]}`
}

// S353-08: a text over a limit is refused before the user is asked,
// with Claude Code's error; S352-10: the extended form takes up to 8
// questions, the terminal form 4.
func TestL3AskUserQuestionLimits(t *testing.T) {
	ctx := context.Background()
	long := `{"questions":[{"question":"Which one?","header":"` + strings.Repeat("x", 49) + `","multiSelect":false,"options":[{"label":"A","description":"a"},{"label":"B","description":"b"}]}]}`
	run := func(extended bool, args string) (*daemontest.Daemon, *client.Client, string, *client.Turn) {
		t.Helper()
		d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { c.Tools.AskUserQuestion.Extended = extended }})
		d.Fake().SetSteps(
			fake.ToolCallStep{CallID: "c1", Tool: "AskUserQuestion", Args: json.RawMessage(args)},
			fake.TextStep{Chunks: []string{"done"}},
		)
		c := d.Client(t)
		sid := session(t, d, c, "controller")
		tr, err := c.TurnSubmitWith(ctx, sid, "ask", client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return d, c, sid, tr
	}
	d, c, sid, tr := run(false, long)
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	if res := toolResult(t, d.Fake(), "c1"); !res.IsError || res.Content != "<tool_use_error>"+interactions.QuestionTooLong+"</tool_use_error>" {
		t.Fatalf("too long: %+v", res)
	}
	if list, err := c.InteractionList(ctx, client.InteractionListOptions{SessionID: sid}); err != nil || len(list) != 0 {
		t.Fatalf("the user was asked: %v %+v", err, list)
	}

	d, _, sid, tr = run(false, manyQuestions(5))
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	if res := toolResult(t, d.Fake(), "c1"); !res.IsError || !strings.Contains(res.Content, "between 1 and 4 questions") {
		t.Fatalf("5 questions in the terminal form: %+v", res)
	}

	d, c, sid, tr = run(true, manyQuestions(8))
	in := pending(t, c, sid)
	qp, err := in.Questions()
	if err != nil || len(qp) != 8 {
		t.Fatalf("8 questions in the extended form: %v %+v", err, qp)
	}
	if _, err := c.InteractionCancel(ctx, in.ID, ""); err != nil {
		t.Fatal(err)
	}
	_ = tr

	d, _, sid, tr = run(true, manyQuestions(9))
	waitTurn(t, d, sid, tr.ID, "COMPLETED")
	if res := toolResult(t, d.Fake(), "c1"); !res.IsError || !strings.Contains(res.Content, "between 1 and 8 questions") {
		t.Fatalf("9 questions in the extended form: %+v", res)
	}
}
