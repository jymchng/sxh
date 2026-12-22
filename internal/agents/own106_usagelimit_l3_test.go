package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// D354-115 (Claude Code 2.1.354, captures
// cc-2.1.354/subagent-results/usage-limit.txt): a background agent a
// plan's usage limit stopped says when the limit resets and that it can
// go on; the turn that resumes it is told that files may have changed,
// once. A server error does neither.
func TestSubagentResumedAfterAUsageLimit(t *testing.T) {
	for _, kind := range []string{"usage_limit", "server"} {
		t.Run(kind, func(t *testing.T) {
			h := start(t)
			h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
				{Name: "parent", Match: "^bg$", Steps: []fake.ScriptStep{calls(taskCall("c1", "the job", "LIMITED go", true)), text("started")}},
				{Name: "child", Match: "^LIMITED", Steps: []fake.ScriptStep{
					calls(fake.ToolCall{ID: "g1", Name: "Glob", Args: []byte(`{"pattern":"*.none"}`)}),
					{Error: &fake.ErrorSpec{Kind: kind, Message: "no more"}},
				}},
				{Name: "resumed", Match: "carry on now", Steps: []fake.ScriptStep{
					calls(fake.ToolCall{ID: "g2", Name: "Glob", Args: []byte(`{"pattern":"*.none"}`)}), text("done now"),
				}},
				{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
			}})
			sid := h.session("p", "controller")
			h.waitTurn(sid, h.submit(sid, "bg"), "COMPLETED")
			h.eventually("the failed notice", func() bool { return len(h.d.Fake().RequestsFor("notice")) > 0 })
			req := h.req("notice", 0)
			var blocks []string
			for _, b := range req.Messages[len(req.Messages)-1].Blocks {
				if tb, ok := b.(providers.TextBlock); ok {
					blocks = append(blocks, tb.Text)
				}
			}
			all := strings.Join(blocks, "")
			if !strings.Contains(all, "<system-reminder>\n<tools-used-before-summary>Glob</tools-used-before-summary>\n</system-reminder>\n<system-reminder>\n[SYSTEM NOTIFICATION") {
				t.Errorf("no note on the tools ahead of the notice: %q", all)
			}
			if strings.Contains(all, "<usage>") {
				t.Errorf("a failed agent's notice has a usage: %q", all)
			}
			limited := kind == "usage_limit"
			if got := strings.Contains(all, "so the same task-id may notify more than once. This agent's work so far is saved. The limit resets at ") &&
				strings.Contains(all, "). Once its requests are accepted again, send the agent a message (SendMessage) to let it continue from where it stopped instead of starting a new agent.</note>") &&
				strings.Contains(all, "You've hit your 5-hour limit · resets "); got != limited {
				t.Errorf("the note on the limit: %v, want %v: %q", got, limited, all)
			}
			child := h.children(sid)[0]
			h.eventually("the child is idle", func() bool { return len(h.events(sid, "subagent.completed")) == 1 })
			if _, err := h.sendRaw(map[string]any{"session_id": sid, "to": child, "message": "carry on now"}); err != nil {
				t.Fatal(err)
			}
			h.eventually("the resumed run", func() bool { return len(h.events(sid, "subagent.completed")) == 2 })
			var texts []string
			for _, r := range h.d.Fake().Requests() {
				if s := allText(r); strings.Contains(s, "carry on now") && !strings.Contains(s, "<summary>Agent") {
					texts = append(texts, s)
				}
			}
			const note = "You were paused, maybe for hours, and can go on now. Files and anything else you looked at before the pause may have changed since. Tool calls that failed at a usage limit can be made again."
			if len(texts) == 0 {
				t.Fatal("the agent was not resumed")
			}
			for i, s := range texts {
				if n := strings.Count(s, note); (n == 1) != limited || n > 1 {
					t.Errorf("request %d of the resumed run has the note %d times", i, n)
				}
			}
		})
	}
}

func allText(r providers.Request) string {
	var b strings.Builder
	for _, m := range r.Messages {
		b.WriteString(m.Text() + "\n")
	}
	return b.String()
}
