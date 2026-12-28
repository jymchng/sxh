package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// OWN-112: in a session without background tasks a SendMessage that
// resumes a finished subagent waits for it and returns its report, and
// no notification follows; with them it answers at once (Claude Code
// 2.1.354, live, capture cc-2.1.354/send-message-resume).
func TestSendMessageWaitsForTheResumedAgent(t *testing.T) {
	const ok = `{"success":true,"message":"Resumed agent. Its final report follows this JSON, framed by the harness."}` + "\n"
	for _, tc := range []struct {
		name     string
		disabled bool
		again    []fake.ScriptStep
		want     string // AGENT stands for the agent's id
	}{
		{"report", true, []fake.ScriptStep{text("second report")}, ok + handback.Frame + "\n  second report"},
		{"tools", true, []fake.ScriptStep{calls(fake.ToolCall{ID: "g1", Name: "Read", Args: []byte(`{"path":"."}`)}), text("read it")},
			ok + "  <tools-used-before-summary>Read</tools-used-before-summary>\n  \n" + handback.Frame + "\n  read it"},
		{"failure", true, []fake.ScriptStep{{Error: &fake.ErrorSpec{Kind: "bad_request", Message: "bad thing"}}},
			`{"success":false,"message":"Agent \"AGENT\" was resumed but failed while running: `},
		{"background tasks on", false, []fake.ScriptStep{text("second report")}, `{"success":true,"message":"Resuming agent the-job","resumedAgentId":"AGENT","pin":{"id":"AGENT",`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := start(t, func(c *config.Config) { c.Agents.DisableBackgroundTasks = tc.disabled })
			rules := []fake.Rule{
				{Name: "parent", Match: "^launch$", Steps: []fake.ScriptStep{calls(taskCall("c1", "the job", "FIRST go", false)), text("done")}},
				{Name: "child", Match: "^FIRST", Steps: []fake.ScriptStep{text("first report")}},
				{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
			}
			h.d.Fake().SetScript(&fake.Script{Rules: rules})
			sid := h.session("p", "controller")
			h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
			h.eventually("the first run ended", func() bool { return len(h.events(sid, "subagent.completed")) == 1 })
			child := h.children(sid)[0]
			if !tc.disabled {
				h.waitNotices(sid, 1) // an unread one would refuse the message
				// Read in a turn of its own, or in the launch's turn when the
				// child ended first: its queued turn is then dequeued.
				h.waitTurn(sid, h.lastTurn(sid), "COMPLETED", "CANCELLED")
				if tr, err := h.d.App.TurnGet(h.ctx, sid, h.lastTurn(sid)); err != nil || tr.Status.String() == "CANCELLED" && tr.Error != "dequeued" {
					t.Fatalf("the notice's turn: %+v, %v", tr, err)
				}
			}
			h.d.Fake().SetScript(&fake.Script{Rules: append([]fake.Rule{
				{Name: "again", Match: "^again$", Steps: []fake.ScriptStep{calls(sendTool("s1", map[string]any{"to": child, "summary": "follow up", "message": "MORE please"})), text("over")}},
				{Name: "resumed", Match: "MORE please", Steps: tc.again},
			}, rules[2])})
			h.waitTurn(sid, h.submit(sid, "again"), "COMPLETED")
			// The notification may reach the turn beside the result: the
			// request with the result is then the notice rule's.
			got := ""
			h.eventually("the result", func() bool {
				for _, req := range append(h.d.Fake().RequestsFor("again"), h.d.Fake().RequestsFor("notice")...) {
					for _, m := range req.Messages {
						for _, b := range m.Blocks {
							if r, ok := b.(providers.ToolResultBlock); ok && r.CallID == "s1" {
								got = r.Content
							}
						}
					}
				}
				return got != ""
			})
			if want := strings.ReplaceAll(tc.want, "AGENT", child); !strings.HasPrefix(got, want) {
				t.Errorf("result %q\nwant   %q", got, want)
			}
			if strings.Contains(got, "agentId:") || strings.Contains(got, "<usage>") {
				t.Errorf("the result has a trailer: %q", got)
			}
			h.eventually("the resumed run ended", func() bool { return len(h.events(sid, "subagent.completed")) == 2 })
			started := h.events(sid, "subagent.started")
			if bg := payload(started[len(started)-1])["background"]; bg != !tc.disabled {
				t.Errorf("subagent.started background %v", bg)
			}
			if !tc.disabled {
				h.waitNotices(sid, 2)
				return
			}
			// Another turn: a notification queued by mistake comes first.
			h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "last", Match: "^last$", Steps: []fake.ScriptStep{text("bye")}}, rules[2]}})
			h.waitTurn(sid, h.submit(sid, "last"), "COMPLETED")
			if n := len(h.d.Fake().RequestsFor("notice")); n != 0 {
				t.Errorf("%d notifications beside the result", n)
			}
		})
	}
}
