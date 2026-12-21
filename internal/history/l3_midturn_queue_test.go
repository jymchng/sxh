package history_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// Mid-turn queue parity with Claude Code 2.1.336
// (docs/cc-parity/midturn-queue.md).

// Several prompts still queued when a turn ends (it ran no more tools, or
// Esc cancelled it) start together as ONE turn, as Claude Code's queue
// processor runs them: the first is the turn's prompt, the others join it
// as user messages ("delivered": "turn_start"), unwrapped. COMP-29,
// COMP-31.
func TestL3QueuedPromptsStartTogether(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", HoldAt: 1, Text: []string{"thinking", " more"}},
		fake.TextStep{Chunks: []string{"C and D"}},
	)
	turnID := e.submit(t, "first")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q1, err := e.c.TurnSubmitWith(ctx(t), e.sid, "queued one: say C", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	q2, err := e.c.TurnSubmitWith(ctx(t), e.sid, "queued two: say D", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx(t), e.sid, turnID); err != nil { // Esc
		t.Fatal(err)
	}
	f.Release("g1")
	e.wait(t, turnID, "CANCELLED")
	e.wait(t, q1.ID, "COMPLETED")
	e.wait(t, q2.ID, "CANCELLED")

	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2 (both queued prompts in one turn)", len(reqs))
	}
	text := requestText(reqs[1])
	if !strings.Contains(text, "queued one: say C") || !strings.Contains(text, "queued two: say D") || strings.Contains(text, "The user sent a new message while you were working:") {
		t.Fatalf("second request:\n%s", text)
	}
	// The prompts waited through the user's stop: one stop reminder
	// follows the last of them, and each text ends in a newline (Claude
	// Code 2.1.353, live: captures cc-2.1.353/stop-reminders p20).
	// The queued prompts are adjacent user messages here (the API joins
	// them into one): their texts are read together.
	var texts []string
	for i := len(reqs[1].Messages) - 1; i >= 0 && reqs[1].Messages[i].Role == providers.RoleUser; i-- {
		var mt []string
		for _, b := range reqs[1].Messages[i].Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				mt = append(mt, tb.Text)
			}
		}
		texts = append(mt, texts...)
	}
	if n := len(texts); n < 3 || texts[n-3] != "queued one: say C\n" || texts[n-2] != "queued two: say D\n" ||
		texts[n-1] != agent.StopReminderText(agent.StopReminderQueued) || strings.Count(text, "before they stopped you") != 1 {
		t.Fatalf("the last user message = %q", texts)
	}
	got, err := e.c.TurnGet(ctx(t), e.sid, q2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Error != "delivered_mid_turn" || got.Metadata["delivered_to"] != q1.ID {
		t.Fatalf("joined turn = %+v", got)
	}
	var joined map[string]any
	for _, it := range e.items(t, false) {
		if it.Type == "user_message" && it.TurnID == q1.ID && strings.Contains(string(it.Content), "say D") {
			_ = json.Unmarshal(it.Content, &joined)
		}
	}
	if joined["delivered"] != "turn_start" || joined["queued_turn_id"] != q2.ID {
		t.Fatalf("joined item = %v", joined)
	}
}

// A prompt submitted with delivery "turn_end" (a slash command's prompt)
// does not join a starting turn: it runs as its own turn after it.
func TestL3TurnEndPromptDoesNotJoin(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", HoldAt: 1, Text: []string{"a", "b"}},
		fake.TextStep{Chunks: []string{"one"}},
		fake.TextStep{Chunks: []string{"two"}},
	)
	turnID := e.submit(t, "first")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q1, err := e.c.TurnSubmitWith(ctx(t), e.sid, "typed prompt", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	q2, err := e.c.TurnSubmitWith(ctx(t), e.sid, "command prompt", client.SubmitOptions{Queue: true, Delivery: "turn_end"})
	if err != nil {
		t.Fatal(err)
	}
	f.Release("g1")
	e.wait(t, turnID, "COMPLETED")
	e.wait(t, q1.ID, "COMPLETED")
	e.wait(t, q2.ID, "COMPLETED")
	if n := len(f.Requests()); n != 3 {
		t.Fatalf("requests = %d, want 3", n)
	}
}

// /goal typed while a turn runs (Claude Code 2.1.336, observed; text
// 2.1.351): the goal is set at once, its "Goal set: <condition>" is taken
// by the running turn at its next tool round as a message the user sent
// meanwhile (not run as a turn of its own), and the goal is checked when
// that turn stops.
func TestL3GoalSetMidTurnFoldsIntoRunningTurn(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Write", Args: writeArgs("a.txt", "one")}}},
		fake.TextStep{Chunks: []string{"two printed"}},
		fake.TextStep{Chunks: []string{`{"met": true, "reason": "two was printed"}`}},
	)
	turnID := e.submit(t, "print one then two")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.GoalSet(ctx(t), e.sid, "the word two has been printed", 0); err != nil {
		t.Fatal(err)
	}
	f.Release("g1")
	e.wait(t, turnID, "COMPLETED")

	var goalItem map[string]any
	for _, it := range e.items(t, false) {
		if it.Type == "user_message" && it.TurnID == turnID && strings.Contains(string(it.Content), "goal_start") {
			_ = json.Unmarshal(it.Content, &goalItem)
		}
	}
	if goalItem["delivered"] != "mid_turn" || goalItem["source"] != "system" || goalItem["trigger"] != "goal_start" {
		t.Fatalf("goal prompt item = %v", goalItem)
	}
	reqs := f.Requests()
	if len(reqs) < 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	second := requestText(reqs[1])
	// Claude Code 2.1.351 (captures cc-2.1.351/r3-tui 21): the queued
	// "Goal set: <condition>" as a message the user sent meanwhile.
	if !strings.Contains(second, "while you were working:\nGoal set: the word two has been printed") ||
		strings.Contains(second, "Stop hook is now active") {
		t.Fatalf("second request:\n%s", second)
	}
	// The goal is evaluated after the running turn (met): no turn of its
	// own runs, and the goal ends.
	deadline := time.Now().Add(10 * time.Second)
	for {
		g, err := e.c.GoalGet(ctx(t), e.sid)
		if err == nil && g == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("goal still set: %+v %v", g, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := len(f.Requests()); n != 3 {
		t.Fatalf("requests = %d, want 3 (two model calls, one evaluation)", n)
	}
	turns, err := e.c.TurnList(ctx(t), e.sid, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range turns {
		if tr.Status == "COMPLETED" && tr.ID != turnID {
			t.Fatalf("a second turn ran: %+v", tr)
		}
	}
}

// Send now that interrupts the turn (the model was answering) marks it
// interrupted_by send_now, on the turn and in turn.cancelled: Claude
// Code draws such an interrupt without its "What should … do instead?"
// question (Fn({isBySendNow})). COMP-30.
func TestL3SendNowCutMarksTurn(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", HoldAt: 1, Text: []string{"a story", " goes on"}},
		fake.TextStep{Chunks: []string{"H"}},
	)
	turnID := e.submit(t, "write a story")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "say H", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := e.c.TurnSendNow(ctx(t), e.sid, false); err != nil || r.Outcome != "delivering" {
		t.Fatalf("send now = %+v, %v", r, err)
	}
	e.wait(t, turnID, "CANCELLED")
	e.wait(t, q.ID, "COMPLETED")
	got, err := e.c.TurnGet(ctx(t), e.sid, turnID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["interrupted_by"] != "send_now" {
		t.Fatalf("cut turn metadata = %v", got.Metadata)
	}

	// An ordinary interrupt is not marked.
	f.SetSteps(fake.ScriptStep{Hold: "g2", HoldAt: 1, Text: []string{"x", "y"}})
	t2 := e.submit(t, "again")
	if err := f.WaitHeld(ctx(t), "g2"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx(t), e.sid, t2); err != nil {
		t.Fatal(err)
	}
	f.Release("g2")
	e.wait(t, t2, "CANCELLED")
	got, err = e.c.TurnGet(ctx(t), e.sid, t2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["interrupted_by"] != "" {
		t.Fatalf("plain interrupt marked: %v", got.Metadata)
	}
}
