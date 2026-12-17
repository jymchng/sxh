package server_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/pkg/client"
)

// A goal set while the session is idle starts a turn whose user message
// is Claude Code 2.1.351's (captures cc-2.1.351/r3-tui 20): the /goal
// command, "<local-command-stdout>Goal set: …", the Stop hook's note,
// one text block each.
func TestGoalStartMessageIsClaudeCodes(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{judge(true, "done"),
		{Name: "work", Match: "Stop hook is now active", Steps: []fake.ScriptStep{{Text: []string{"On it."}}}}}})
	g, err := e.c.GoalSet(ctx, e.sid, "the build is green", 0)
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(g.TurnID, "COMPLETED")
	reqs := e.d.Fake().RequestsFor("work")
	if len(reqs) != 1 {
		t.Fatalf("%d work requests", len(reqs))
	}
	// The user message that carries the goal (the system messages after
	// it hold the environment).
	var texts []string
	for _, m := range reqs[0].Messages {
		if m.Role != providers.RoleUser || !strings.Contains(m.Text(), "Goal set: ") {
			continue
		}
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok && !strings.HasPrefix(tb.Text, "<system-reminder>") {
				texts = append(texts, tb.Text)
			}
		}
	}
	want := goals.StartBlocks("the build is green")
	if len(texts) != len(want) {
		t.Fatalf("the goal's message: %q", texts)
	}
	for i := range want {
		if texts[i] != want[i] {
			t.Errorf("block %d = %q, want %q", i, texts[i], want[i])
		}
	}
}

// A goal set while a turn runs: the running turn takes "Goal set:
// <condition>" at its next tool round as a message the user sent
// meanwhile, without the Stop hook's note (Claude Code 2.1.351, captures
// cc-2.1.351/r3-tui 21), also when the history is rebuilt.
func TestGoalSetMidTurnIsAUserMessage(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	f := e.d.Fake()
	f.SetScript(&fake.Script{Rules: []fake.Rule{judge(true, "done"),
		{Name: "work", Match: "^work", Steps: []fake.ScriptStep{
			{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Bash", Args: []byte(`{"command":"true"}`)}}},
		}},
		{Name: "noted", Match: "Goal set: ", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"Noted."}}}},
	}})
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "work", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := f.WaitHeld(wctx, "g1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.GoalSet(ctx, e.sid, "mid.txt exists", 0); err != nil {
		t.Fatal(err)
	}
	f.Release("g1")
	e.waitTurn(tr.ID, "COMPLETED")
	e.waitIdle()
	want := agent.MidTurnText("Goal set: mid.txt exists")
	reqs := f.RequestsFor("noted")
	if len(reqs) == 0 {
		t.Fatal("the running turn did not take the goal")
	}
	text := requestText(reqs[0])
	if !strings.Contains(text, want) || strings.Contains(text, "Stop hook is now active") {
		t.Fatalf("the goal taken mid-turn is not %q:\n%s", want, text)
	}
	// Rebuilt from storage: the same message.
	if _, err := e.c.TurnSubmitWith(ctx, e.sid, "Goal set: again", client.SubmitOptions{}); err != nil {
		t.Fatal(err)
	}
	e.waitIdle()
	reqs = f.RequestsFor("noted")
	if n := strings.Count(requestText(reqs[len(reqs)-1]), want); n != 1 {
		t.Fatalf("the rebuilt history has the mid-turn goal %d times, want 1:\n%s", n, requestText(reqs[len(reqs)-1]))
	}
}
