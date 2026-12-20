package agents_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// entryOf reads the session's session.overview entry.
func (h *harness) entryOf(sid string) client.OverviewEntry {
	h.t.Helper()
	ov, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{WorkspacePath: h.ws})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, e := range ov.Sessions {
		if e.SessionID == sid {
			return e
		}
	}
	h.t.Fatal("session missing from the overview")
	return client.OverviewEntry{}
}

// waitEntry waits for the session's entry to have status and activity.
func (h *harness) waitEntry(sid, status, activity string) client.OverviewEntry {
	h.t.Helper()
	var e client.OverviewEntry
	h.eventually("overview "+status+" "+activity, func() bool {
		e = h.entryOf(sid)
		return e.Status == status && (activity == "" || e.Activity == activity)
	})
	return e
}

// HUB-03 (hubstate): session.overview groups a background session as
// Claude Code 2.1.351's agents view does, by the job state its
// end-of-turn classifier wrote (docs/cc-parity/captures/cc-2.1.351/
// hubstate): a turn that says it goes on is working, a question needs
// input, a finished one is idle with its result; Esc leaves the session
// as it was, a stop from an agents view reads stopped; a permission
// prompt reads Claude Code's needs; an API error the user can fix needs
// input.
func TestOverviewGroupsLikeClaudeCodesAgentsView(t *testing.T) {
	on := true
	h := start(t, func(c *config.Config) {
		c.Agents.JobStateDetail = &on
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "ask"}}
	})
	touch, _ := json.Marshal(map[string]any{"command": "touch perm.txt"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "cls-working", MatchSystem: "HANDED OVER", Match: "deploy is rolling", Then: "repeat_last", Steps: []fake.ScriptStep{
			text(`{"state":"working","detail":"waiting on the deploy","tempo":"idle"}`)}},
		{Name: "cls-done", MatchSystem: "HANDED OVER", Then: "repeat_last", Steps: []fake.ScriptStep{
			text(`{"state":"done","detail":"answered","tempo":"idle","output":{"result":"pong"}}`)}},
		{Name: "deploy", Match: "^deploy$", Steps: []fake.ScriptStep{text("The deploy is rolling; I will check back when it is out.")}},
		{Name: "ping", Match: "^ping$", Then: "repeat_last", Steps: []fake.ScriptStep{text("pong")}},
		{Name: "ask", Match: "^ask$", Steps: []fake.ScriptStep{text("Which region should I use, eu or us?")}},
		{Name: "slow", Match: "^slow", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"never shown"}, Hold: "slow"}}},
		{Name: "perm", Match: "^perm$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "p1", Name: "Bash", Args: touch}), text("made it")}},
		{Name: "overload", Match: "^overload$", Steps: []fake.ScriptStep{{Error: &fake.ErrorSpec{Kind: "overloaded", Message: "Overloaded"}}}},
	}})
	bg := func(name string) string {
		sid := h.session(name, "controller")
		if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid, "background": "true"}, nil); err != nil {
			t.Fatal(err)
		}
		return sid
	}

	// The classifier says the session goes on: Working.
	s1 := bg("deploy")
	h.waitTurn(s1, h.submit(s1, "deploy"), "COMPLETED")
	if e := h.waitEntry(s1, "working", "waiting on the deploy"); e.Job == nil || e.Job.State != "working" {
		t.Fatalf("working: %+v", e)
	}
	// Done, with the classifier's result: Completed, the result.
	s2 := bg("ping")
	h.waitTurn(s2, h.submit(s2, "ping"), "COMPLETED")
	h.waitEntry(s2, "idle", "pong")
	// A trailing question (decided without the model): Needs input.
	s3 := bg("ask")
	h.waitTurn(s3, h.submit(s3, "ask"), "COMPLETED")
	h.waitEntry(s3, "needs_input", "")

	// Esc on a finished session keeps it finished; its text is the
	// interrupted prompt. A stop from an agents view reads stopped.
	tid := h.submit(s2, "slow one")
	if err := h.d.Fake().WaitHeld(h.ctx, "slow"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.TurnCancel(h.ctx, s2, tid); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(s2, tid, "CANCELLED")
	h.waitEntry(s2, "idle", "slow one")
	tid = h.submit(s1, "slow two")
	if err := h.d.Fake().WaitHeld(h.ctx, "slow"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.TurnCancel(h.ctx, s1, tid); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(s1, tid, "CANCELLED")
	h.waitEntry(s1, "working", "slow two")
	tid = h.submit(s1, "slow three")
	if err := h.d.Fake().WaitHeld(h.ctx, "slow"); err != nil {
		t.Fatal(err)
	}
	if err := h.c.Do(h.ctx, "turn.cancel", map[string]any{"session_id": s1, "turn_id": tid, "stop": true}, nil); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(s1, tid, "CANCELLED")
	h.waitEntry(s1, "stopped", "stopped")

	// A permission prompt: Claude Code's needs.
	s4 := bg("perm")
	h.submit(s4, "perm")
	h.waitEntry(s4, "needs_input", "approve Bash: touch perm.txt")

	// An overloaded API: the user can retry, the error is kept.
	s5 := bg("overload")
	h.waitTurn(s5, h.submit(s5, "overload"), "FAILED")
	// The job state is written right after the turn fails: until then
	// the entry already needs input, with the plain activity.
	var e client.OverviewEntry
	h.eventually("overview of the overloaded turn", func() bool {
		e = h.entryOf(s5)
		return e.Status == "needs_input" && strings.Contains(e.Activity, " — ")
	})
	if !strings.Contains(e.Activity, " — ") || !strings.Contains(e.Activity, " · ") || e.Error == "" {
		t.Fatalf("overloaded: %+v", e)
	}
}
