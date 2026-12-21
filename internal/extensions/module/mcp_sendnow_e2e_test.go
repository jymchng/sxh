package extmodule_test

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/pkg/client"
)

// resultsByCall returns the request's tool results by call id.
func resultsByCall(req providers.Request) map[string]providers.ToolResultBlock {
	out := map[string]providers.ToolResultBlock{}
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if tr, ok := b.(providers.ToolResultBlock); ok {
				out[tr.CallID] = tr
			}
		}
	}
	return out
}

// waitTurnDone waits for the turn's end and returns it.
func (e *env) waitTurnDone(sid, id string) client.Turn {
	e.t.Helper()
	var got client.Turn
	waitFor(e.t, "the end of turn "+id, func() bool {
		if err := e.c.Do(context.Background(), "turn.get", map[string]any{"session_id": sid, "turn_id": id}, &got); err != nil {
			return false
		}
		return got.Status == "COMPLETED" || got.Status == "FAILED" || got.Status == "CANCELLED"
	})
	return got
}

// sendNowDuringSlowCall runs a response with a slow MCP call (c1) and a
// second MCP call (c2), queues a prompt while c1 runs and sends it now.
// It returns the first turn, the queued one and the session.
func sendNowDuringSlowCall(t *testing.T, e *env, ms int) (first, queued client.Turn, sid string) {
	t.Helper()
	ctx := context.Background()
	sid = e.session(e.c, "admin")
	e.d.Fake().SetOnExhausted("echo")
	e.d.Fake().SetSteps(
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "c1", Name: "mcp__test__slow", Args: json.RawMessage(`{"ms":` + itoa(ms) + `}`)},
			{ID: "c2", Name: "mcp__test__echo", Args: json.RawMessage(`{"text":"second"}`)},
		}},
		fake.TextStep{Chunks: []string{"read the message"}},
		fake.TextStep{Chunks: []string{"got the result"}},
	)
	tr := e.submit(sid, "be slow")
	waitFor(t, "the slow call", func() bool {
		for _, ev := range e.events(sid, "tool.call_requested") {
			if ev["call_id"] == "c1" {
				return true
			}
		}
		return len(e.d.Fake().Requests()) >= 1
	})
	time.Sleep(400 * time.Millisecond) // the call is on its server
	q, err := e.c.TurnSubmitWith(ctx, sid, "hello now", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.c.TurnSendNow(ctx, sid, false)
	if err != nil || r.Outcome != "delivering" {
		t.Fatalf("send now = %+v, %v", r, err)
	}
	return e.waitTurnDone(sid, tr.ID), e.waitTurnDone(sid, q.ID), sid
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

var movedForMessageRE = regexp.MustCompile(`^MCP tool "test/slow" was moved to the background as task (mcpt_[A-Za-z0-9]+) so that a message that arrived while it was running can reach you; it was not interrupted and keeps running; you'll receive a notification with the result when it completes\. You can keep working in the meantime\. To stop it, use TaskStop with task_id "(mcpt_[A-Za-z0-9]+)"\. Note: it does not survive a restart of sxh-daemon\.$`)

// A message sent now while an MCP call runs (Claude Code 2.1.351 to
// 2.1.353, live: captures cc-2.1.353/mcp-send-now and tool-call-markers
// p7): the call moves to the background as an MCP task and is not cut;
// the call of the response that had not started does not run and reads
// "The user doesn't want to take this action right now. …"; the message
// reaches the model in the same turn; the task's result comes later in
// Claude Code's <task-notification>.
func TestSendNowMovesARunningMCPCallToTheBackground(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, nil)
	first, queued, sid := sendNowDuringSlowCall(t, e, 2500)
	if first.Status != "COMPLETED" {
		t.Fatalf("the turn was not kept: %s (%s)", first.Status, first.Error)
	}
	if queued.Status != "CANCELLED" { // delivered inside the running turn
		t.Fatalf("the queued prompt = %s (%s)", queued.Status, queued.Error)
	}
	reqs := e.d.Fake().Requests()
	got := resultsByCall(reqs[1])
	m := movedForMessageRE.FindStringSubmatch(got["c1"].Content)
	if m == nil || m[1] != m[2] || got["c1"].IsError {
		t.Fatalf("the moved call = %+v", got["c1"])
	}
	if got["c2"].Content != "The user doesn't want to take this action right now. STOP what you are doing and wait for the user to tell you how to proceed." || !got["c2"].IsError {
		t.Fatalf("the call that had not started = %+v", got["c2"])
	}
	text := reqText(reqs[1])
	if !strings.Contains(text, "hello now") || strings.Contains(text, "Request interrupted by user") {
		t.Fatalf("the message is not in the turn, or an interruption was recorded:\n%s", text)
	}
	tasks, err := e.c.MCPTasks(context.Background(), sid)
	if err != nil || len(tasks) != 1 || tasks[0].ID != m[1] || tasks[0].CallID != "c1" {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	// The task's end.
	want := "<task-notification>\n<task-id>" + m[1] + "</task-id>\n<status>completed</status>\n<summary>MCP task " + m[1] +
		" (test/slow) completed.</summary>\n<result>\nslow done after 2500ms\n</result>\n</task-notification>"
	waitFor(t, "the task's notification", func() bool {
		for _, r := range e.d.Fake().Requests() {
			for _, msg := range r.Messages {
				for _, b := range msg.Blocks {
					if tb, ok := b.(providers.TextBlock); ok && strings.Contains(tb.Text, want) {
						return true
					}
				}
			}
		}
		return false
	})
}

// With background tasks off nothing can move: send now cuts the turn as
// Esc does (2.1.353 with CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1, live,
// tool-call-markers p7n), and the message runs as the next turn with no
// stop reminder.
func TestSendNowCutsAnMCPCallWhenNothingCanMove(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, false, func(c *config.Config) { c.Agents.DisableBackgroundTasks = true })
	first, queued, sid := sendNowDuringSlowCall(t, e, 60000)
	if first.Status != "CANCELLED" || queued.Status != "COMPLETED" {
		t.Fatalf("turns = %s, %s", first.Status, queued.Status)
	}
	reqs := e.d.Fake().Requests()
	last := reqs[len(reqs)-1]
	got := resultsByCall(last)
	if got["c1"].Content != tools.UserStoppedRunning {
		t.Fatalf("the cut call = %q", got["c1"].Content)
	}
	if got["c2"].Content != tools.UserRejected {
		t.Fatalf("the call that had not started = %q", got["c2"].Content)
	}
	text := reqText(last)
	if !strings.Contains(text, "Request interrupted by user for tool use") || !strings.Contains(text, "hello now") ||
		strings.Contains(text, "before they stopped you") || strings.Contains(text, agent.RejectedSiblingText) {
		t.Fatalf("the next request:\n%s", text)
	}
	if tasks, _ := e.c.MCPTasks(context.Background(), sid); len(tasks) != 0 {
		t.Fatalf("tasks = %+v", tasks)
	}
}
