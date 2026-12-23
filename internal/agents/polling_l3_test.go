package agents_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// A parent that polls its background child instead of waiting for the
// completion notification (side-by-side 2026-12-03 row 11.3, AGENT-20):
// a ScheduleWakeup while the child runs is refused, and a message to the
// child after it finished but before the parent read its notification is
// refused too (it would resume the child for a status ping, then notify
// again). The child runs once and the parent gets one notice: it finished
// during the parent's turn, so the turn takes it at its next tool round
// (BG-29, Claude Code's priority "next" task notification), and from
// there it is read. After the notice, a message resumes the child (a real
// follow-up, Claude Code's SendMessage); the resumed run notifies the
// parent again when it ends (as in Claude Code), and that is the end of it.
// The fake answers a notification turn from its first position again, so
// each notice gets its own rule (one that sent again would resume the
// child in a loop).
func TestParentPollingIsRefusedAndNoticeIsSingle(t *testing.T) {
	h := start(t)
	wake, _ := json.Marshal(map[string]any{"delay_seconds": 30, "prompt": "check on pollee"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^poll$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "pollee", "POLLEE go", true)),
			calls(fake.ToolCall{ID: "w1", Name: "ScheduleWakeup", Args: wake}),
			{ToolCalls: []fake.ToolCall{sendCall("s1", "pollee", "status?", nil)}, Hold: "parent-poll"},
			text("waiting"),
		}},
		{Name: "child", Match: "^POLLEE", Steps: []fake.ScriptStep{{Text: []string{"pollee result"}, Hold: "pollee"}}},
		{Name: "notice", Match: "(?s)<summary>Agent \".*pollee result", Steps: []fake.ScriptStep{
			calls(sendCall("s2", "pollee", "now also do X", nil)),
			text("noted"),
		}},
		{Name: "notice-followup", Match: "(?s)<summary>Agent \".*did X", Steps: []fake.ScriptStep{text("X is done")}},
		{Name: "followup", Match: "The coordinator sent a message", Steps: []fake.ScriptStep{{Text: []string{"did X"}, Hold: "followup"}}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "poll")
	ctx, cancel := context.WithTimeout(h.ctx, 20*time.Second)
	defer cancel()
	if err := h.d.Fake().WaitHeld(ctx, "parent-poll"); err != nil {
		t.Fatal(err)
	}
	reqs := h.d.Fake().RequestsFor("parent")
	launch := toolResultText(reqs[1].Messages[len(reqs[1].Messages)-1])
	if !strings.Contains(launch, "You will be notified automatically when it completes.") || !strings.Contains(launch, "do not report, assume, or predict them") {
		t.Fatalf("background launch result %q", launch)
	}
	if got := toolResultText(reqs[2].Messages[len(reqs[2].Messages)-1]); !strings.Contains(got, "Not scheduled: 1 background subagent") {
		t.Fatalf("ScheduleWakeup while a child runs: %q", got)
	}

	// The child finishes while the parent's turn still runs.
	h.d.Fake().Release("pollee")
	h.eventually("child completion", func() bool { return len(h.events(sid, "subagent.completed")) == 1 })
	// The notice is queued asynchronously after the event: wait for it,
	// so that the parent's next tool round takes it.
	h.eventually("the queued completion notice", func() bool {
		turns, err := h.d.App.TurnList(h.ctx, sid, 20)
		if err != nil {
			return false
		}
		for _, tr := range turns {
			if tr.Metadata[application.MetaTrigger] == "task_notification" {
				return true
			}
		}
		return false
	})
	h.d.Fake().Release("parent-poll")
	h.waitTurn(sid, tid, "COMPLETED")
	// The send ran before the turn took the notice: refused. The notice
	// then follows its result in the same request.
	nr := h.d.Fake().RequestsFor("notice")
	if len(nr) == 0 {
		t.Fatal("the running turn never received the completion notice")
	}
	msgs := nr[0].Messages
	if got := toolResultText(msgs[len(msgs)-2]); !strings.Contains(got, "result_pending") ||
		!strings.Contains(got, "already finished") {
		t.Fatalf("message to a finished child with an unread notice: %q", got)
	}
	h.d.Fake().Release("followup")

	// One notification turn for the first run; from it, a message resumes
	// the child, whose run notifies the parent once more.
	notices := func() (first, second []string) {
		turns, err := h.d.App.TurnList(h.ctx, sid, 20)
		if err != nil {
			return nil, nil
		}
		for _, tr := range turns {
			if tr.Metadata[application.MetaTrigger] != "task_notification" {
				continue
			}
			if strings.Contains(tr.Input, "did X") {
				second = append(second, tr.ID)
			} else {
				first = append(first, tr.ID)
			}
		}
		return first, second
	}
	var second []string
	h.eventually("the follow-up's notification turn", func() bool {
		_, second = notices()
		return len(second) == 1
	})
	h.waitTurn(sid, second[0], "COMPLETED")
	if first, second := notices(); len(first) != 1 || len(second) != 1 {
		t.Fatalf("notification turns: %d for the first run, %d for the follow-up (want 1 and 1)", len(first), len(second))
	}
	if first, _ := notices(); len(first) == 1 {
		tr, err := h.d.App.TurnGet(h.ctx, sid, first[0])
		if err != nil || tr.Error != application.ErrDeliveredMidTurn || tr.Metadata["delivered_to"] != tid {
			t.Fatalf("the first notice was not taken by the running turn: %+v %v", tr, err)
		}
	}
	child := h.children(sid)[0]
	st, done := h.events(sid, "subagent.started"), h.events(sid, "subagent.completed")
	if len(st) != 2 || len(done) != 2 || payload(st[1])["source"] != "message" {
		t.Fatalf("runs: %d started, %d completed (want the first run and one resume by message)", len(st), len(done))
	}
	if r := h.d.Fake().RequestsFor("notice"); len(r) < 2 || !strings.Contains(toolResultText(r[1].Messages[len(r[1].Messages)-1]), `"resumedAgentId":`) {
		t.Fatalf("follow-up from the notification turn was not a resume")
	}
	turns, err := h.d.App.TurnList(h.ctx, child, 20)
	if err != nil || len(turns) != 2 {
		t.Fatalf("child turns: %d %v (want the first run and the follow-up)", len(turns), err)
	}
}
