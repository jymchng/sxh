package agents_test

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// noticeOf runs a background subagent whose steps are child and returns
// the parent's <task-notification> text and the child's requests.
func noticeOf(t *testing.T, child []fake.ScriptStep) (string, []providers.Request) {
	t.Helper()
	providers.ForgetMaxTokens()
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^bg$", Steps: []fake.ScriptStep{
			calls(taskCall("c1", "review job", "OLCHILD go", true)),
			text("started it"),
		}},
		{Name: "child", Match: "^OLCHILD", Steps: child},
		{Name: "notice", Match: "<summary>Agent \"", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	tid := h.submit(sid, "bg")
	h.waitTurn(sid, tid, "COMPLETED")
	var notice providers.Request
	h.eventually("notification turn", func() bool {
		r := h.d.Fake().RequestsFor("notice")
		if len(r) == 0 {
			return false
		}
		notice = r[0]
		return true
	})
	return notice.Messages[len(notice.Messages)-1].Text(), h.d.Fake().RequestsFor("child")
}

// OUT-06, OUT-08 (L3): a subagent's report cut at the output limit is
// restated and the whole report reaches the parent's <result>.
func TestSubagentCutReportReachesResultL3(t *testing.T) {
	last, reqs := noticeOf(t, []fake.ScriptStep{
		{Text: []string{"partial rev"}, StopReason: providers.StopMaxTokens},
		text("the whole review, briefly"),
	})
	if !strings.Contains(last, "<status>completed</status>") || !strings.Contains(last, "<result>the whole review, briefly</result>") {
		t.Fatalf("notice %q", last)
	}
	if len(reqs) != 2 {
		t.Fatalf("child requests = %d", len(reqs))
	}
	if got := reqs[1].Messages[len(reqs[1].Messages)-1].Text(); got != agent.OutputLimitReminder(agent.OutputLimitRestate) {
		t.Fatalf("continuation %q", got)
	}
}

// OUT-09 (L3): continuations spent, the subagent failed: its notice is
// Claude Code's "terminated early" with the output-limit error, never
// empty (2.1.358, live: auto-agent-ends; before, the error was the
// result of a completed agent).
func TestSubagentCutExhaustedResultL3(t *testing.T) {
	cut := fake.ScriptStep{Text: []string{"cut"}, StopReason: providers.StopMaxTokens}
	last, reqs := noticeOf(t, []fake.ScriptStep{cut, cut, cut, cut})
	if len(reqs) != 1+agent.OutputLimitAttempts {
		t.Fatalf("child requests = %d", len(reqs))
	}
	last = strings.ReplaceAll(last, "&#39;", "'")
	if !strings.Contains(last, "<status>failed</status>") ||
		!strings.Contains(last, "failed: Agent terminated early due to an API error: API Error: Claude's response exceeded the ") ||
		!strings.Contains(last, "output token maximum. To configure this behavior, set the CLAUDE_CODE_MAX_OUTPUT_TOKENS environment variable. (error type max_output_tokens)") {
		t.Fatalf("notice %q", last)
	}
}
