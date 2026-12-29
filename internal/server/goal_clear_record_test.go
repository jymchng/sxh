package server_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// A user's /goal clear that cleared a goal leaves Claude Code's record
// for the model (2.1.358, live, auto-tui-goal): the command and
// "Goal cleared: <condition>", read with the next message. A clear
// while the goal's turn runs waits for the turn's end; a clear without
// a goal leaves nothing here (the client records "No goal set").
func TestE1GoalClearLeavesARecord(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{
		Rules:    []fake.Rule{judge(false, "not yet")},
		Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"working"}, Hold: "goal-turn"}}, Then: "repeat_last"},
	})
	g, err := e.c.GoalSet(ctx, e.sid, "zcond never", 50)
	if err != nil {
		t.Fatal(err)
	}
	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := e.d.Fake().WaitHeld(hctx, "goal-turn"); err != nil {
		t.Fatalf("goal turn did not reach the model: %v", err)
	}
	if cleared, err := e.c.GoalClear(ctx, e.sid); err != nil || !cleared {
		t.Fatalf("clear: %v %v", cleared, err)
	}
	e.d.Fake().Release("goal-turn")
	e.waitTurn(g.TurnID, "COMPLETED")
	e.waitIdle()
	if cleared, err := e.c.GoalClear(ctx, e.sid); err != nil || cleared {
		t.Fatalf("second clear: %v %v", cleared, err)
	}
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"fine"}}}, Then: "repeat_last"}})
	e.submit("znext prompt")
	reqs := e.d.Fake().Requests()
	var texts []string
	for _, m := range reqs[len(reqs)-1].Messages {
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok && m.Role == providers.RoleUser {
				texts = append(texts, tb.Text)
			}
		}
	}
	at := -1
	for n, x := range texts {
		if strings.Contains(x, "<command-args>clear</command-args>") {
			at = n
		}
	}
	const cmd = "<command-name>/goal</command-name>\n            <command-message>goal</command-message>\n            <command-args>clear</command-args>"
	if at < 0 || at+2 >= len(texts) || texts[at] != cmd ||
		texts[at+1] != "<local-command-stdout>Goal cleared: zcond never</local-command-stdout>" || texts[at+2] != "znext prompt" {
		t.Fatalf("the record before the next prompt: %q", texts)
	}
	if n := strings.Count(strings.Join(texts, "\n"), "Goal cleared:"); n != 1 {
		t.Fatalf("%d records, want 1", n)
	}
}
