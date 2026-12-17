package history_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// D347-22 (Claude Code 2.1.347: "Send now" no longer sometimes stops a
// subagent instead of moving it to the background): send now right
// after a foreground Agent call starts moves the subagent to the
// background; the turn is not interrupted, the subagent goes on and
// reports, and the queued prompt reaches the turn.
func TestL3SendNowMovesStartingAgent(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Agents.UserDir = t.TempDir()
	}})
	f := e.d.Fake()
	task, _ := json.Marshal(map[string]any{"description": "alpha", "prompt": "KID", "run_in_background": false})
	f.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: task}}}, {Text: []string{"parent read it"}},
		}},
		{Name: "kid", Match: "^KID$", Steps: []fake.ScriptStep{{Hold: "kid", Text: []string{"kid report"}}}},
		{Name: "notice", Match: "<task-notification>", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}, Then: "repeat_last"},
	}})
	turnID := e.submit(t, "spawn")
	app := e.d.App
	waitFor(t, "the subagent", func() bool {
		kids, err := app.SessionListFiltered(context.Background(), application.SessionFilter{ParentSessionID: e.sid, Kind: "subagent"})
		return err == nil && len(kids) == 1
	})
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "and one more thing", client.SubmitOptions{Queue: true})
	if err != nil || q.Status != "QUEUED" {
		t.Fatalf("queued turn = %+v, %v", q, err)
	}
	if r, err := e.c.TurnSendNow(ctx(t), e.sid, false); err != nil || r.Outcome != "delivering" {
		t.Fatalf("send now = %+v, %v", r, err)
	}
	e.wait(t, q.ID, "CANCELLED") // delivered inside the running turn
	e.wait(t, turnID, "COMPLETED")
	if err := f.WaitHeld(ctx(t), "kid"); err != nil {
		t.Fatal(err)
	}
	f.Release("kid")
	waitFor(t, "the subagent's report", func() bool {
		for _, r := range f.Requests() {
			if strings.Contains(requestText(r), "kid report") {
				return true
			}
		}
		return false
	})
	kids, _ := app.SessionListFiltered(context.Background(), application.SessionFilter{ParentSessionID: e.sid, Kind: "subagent"})
	if len(kids) != 1 {
		t.Fatalf("subagents = %+v", kids)
	}
	time.Sleep(100 * time.Millisecond)
	got, err := e.c.TurnGet(ctx(t), e.sid, turnID)
	if err != nil || got.Status != "COMPLETED" {
		t.Fatalf("parent turn = %+v, %v", got, err)
	}
}
