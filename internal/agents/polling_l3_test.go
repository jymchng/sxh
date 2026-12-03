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
// a schedule_wakeup while the child runs is refused, and a message to the
// child after it finished but before the parent read its notification is
// refused too (it would resume the child for a status ping, then notify
// again). The child runs once, the parent gets one notice and one
// notification turn. After the notice, a message resumes the child (a real
// follow-up, Claude Code's SendMessage).
func TestParentPollingIsRefusedAndNoticeIsSingle(t *testing.T) {
	h := start(t)
	wake, _ := json.Marshal(map[string]any{"delay_seconds": 30, "prompt": "check on pollee"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^poll$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "pollee", "POLLEE go", true)),
			calls(fake.ToolCall{ID: "w1", Name: "schedule_wakeup", Args: wake}),
			{ToolCalls: []fake.ToolCall{sendCall("s1", "pollee", "status?", nil)}, Hold: "parent-poll"},
			text("waiting"),
		}},
		{Name: "child", Match: "^POLLEE", Steps: []fake.ScriptStep{{Text: []string{"pollee result"}, Hold: "pollee"}}},
		{Name: "notice", Match: "task_notification", Steps: []fake.ScriptStep{
			calls(sendCall("s2", "pollee", "now also do X", nil)),
			text("noted"),
		}},
		{Name: "followup", Match: "agent_message", Steps: []fake.ScriptStep{text("did X")}},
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
	if !strings.Contains(launch, "notified automatically") || !strings.Contains(launch, "Do not poll it") {
		t.Fatalf("background launch result %q", launch)
	}
	if got := toolResultText(reqs[2].Messages[len(reqs[2].Messages)-1]); !strings.Contains(got, "Not scheduled: 1 background subagent") {
		t.Fatalf("schedule_wakeup while a child runs: %q", got)
	}

	// The child finishes while the parent's turn still runs.
	h.d.Fake().Release("pollee")
	h.eventually("child completion", func() bool { return len(h.events(sid, "subagent.completed")) == 1 })
	h.d.Fake().Release("parent-poll")
	h.waitTurn(sid, tid, "COMPLETED")
	reqs = h.d.Fake().RequestsFor("parent")
	if got := toolResultText(reqs[3].Messages[len(reqs[3].Messages)-1]); !strings.Contains(got, "result_pending") ||
		!strings.Contains(got, "already finished") {
		t.Fatalf("message to a finished child with an unread notice: %q", got)
	}

	// Exactly one notification turn; from it, a message resumes the child.
	var notice string
	h.eventually("one notification turn", func() bool {
		turns, err := h.d.App.TurnList(h.ctx, sid, 20)
		if err != nil {
			return false
		}
		n := 0
		for _, tr := range turns {
			if tr.Metadata[application.MetaTrigger] == "task_notification" {
				n++
				notice = tr.ID
			}
		}
		return n == 1
	})
	h.waitTurn(sid, notice, "COMPLETED")
	child := h.children(sid)[0]
	h.eventually("the follow-up resumed the child once", func() bool {
		st, done := h.events(sid, "subagent.started"), h.events(sid, "subagent.completed")
		return len(st) == 2 && len(done) == 2 && payload(st[1])["source"] == "message"
	})
	if r := h.d.Fake().RequestsFor("notice"); len(r) < 2 || !strings.Contains(toolResultText(r[1].Messages[len(r[1].Messages)-1]), "Resumed") {
		t.Fatalf("follow-up from the notification turn was not a resume")
	}
	turns, err := h.d.App.TurnList(h.ctx, child, 20)
	if err != nil || len(turns) != 2 {
		t.Fatalf("child turns: %d %v (want the first run and the follow-up)", len(turns), err)
	}
}
