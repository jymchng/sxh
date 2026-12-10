package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// TestLiveQueuedSubagentNoticeIsHidden (owner bug 2026-12-03, COMP-28):
// against a real sxh-daemon, a background agent finishes while the parent turn
// is still running, so its completion notice is queued behind that turn
// (EnqueueInput, source "subagent"). It is not a queued user message, and
// once delivered it is not a user prompt.
func TestLiveQueuedSubagentNoticeIsHidden(t *testing.T) {
	l := startTUI5Live(t)
	args, _ := json.Marshal(map[string]any{"description": "Inspect long file", "prompt": "BGCHILD inspect long.txt", "run_in_background": true})
	l.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn an agent$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: args}}},
			{Text: []string{"Parent-still-working.\n", "Parent-done-marker."}, Hold: "parent", HoldAt: 1},
		}},
		// The child finishes once the parent streams its last step: a
		// notice that arrived before the parent's next tool round would
		// be taken by that round (BG-29) instead of queueing.
		{Name: "child", Match: "^BGCHILD", Steps: []fake.ScriptStep{{Text: []string{"long.txt has 400 lines."}, Hold: "child"}}},
		{Name: "notified", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"The agent reported 400 lines."}}}},
	}})
	t.Cleanup(l.d.Fake().ReleaseAll)
	l.typeText("spawn an agent")
	l.key("enter")
	l.waitText("Parent-still-working.")
	l.d.Fake().Release("child")
	l.waitFor("the queued completion notice", func(string) bool {
		q := l.m.s.QueuedTurns()
		return len(q) == 1 && q[0].Source() == "subagent"
	})
	s := l.screen()
	for _, bad := range []string{"task-notification", "Queued", "Press up", "to send now"} {
		if strings.Contains(s, bad) {
			t.Fatalf("the queued notice shows as a queued prompt (%q):\n%s", bad, s)
		}
	}
	if l.m.queuedCount() != 0 || l.m.comp.Placeholder() != "" {
		t.Fatalf("count %d placeholder %q", l.m.queuedCount(), l.m.comp.Placeholder())
	}
	l.key("up")
	if v := l.m.comp.Value(); strings.Contains(v, "task-notification") {
		t.Fatalf("Up pulled the notice into the composer: %q", v)
	}
	if len(l.m.s.QueuedTurns()) != 1 {
		t.Fatal("Up removed the notice from the daemon queue")
	}
	l.m.comp.SetValue("")
	l.d.Fake().Release("parent")
	l.waitText("Parent-done-marker.")
	s = l.waitText("The agent reported 400 lines.")
	if strings.Contains(s, "task-notification") {
		t.Fatalf("the delivered notice renders as a prompt:\n%s", s)
	}
}
