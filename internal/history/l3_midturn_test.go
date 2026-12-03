package history_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// Mid-turn delivery (COMP-31, docs/protocol/turns.md): a prompt queued
// while a turn runs tools reaches the model at the next tool round, inside
// the same turn, wrapped like Claude Code's queued_command attachment.
func TestL3QueuedPromptDeliveredMidTurn(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "c1", Name: "write_file", Args: writeArgs("a.txt", "one")}}},
		fake.ScriptStep{ToolCalls: []fake.ToolCall{{ID: "c2", Name: "write_file", Args: writeArgs("b.txt", "two")}}},
		fake.TextStep{Chunks: []string{"done, and the reviewers too"}},
	)
	turnID := e.submit(t, "start the work")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "spawn 7 reviewers later", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if q.Status != "QUEUED" {
		t.Fatalf("queued turn = %+v", q)
	}
	f.Release("g1")
	e.wait(t, turnID, "COMPLETED")

	reqs := f.Requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3 (the queued prompt must not run as its own turn)", len(reqs))
	}
	want := "The user sent a new message while you were working:\nspawn 7 reviewers later\n"
	if strings.Contains(requestText(reqs[0]), "spawn 7") {
		t.Fatal("queued prompt reached the model before the tool round ended")
	}
	if !strings.Contains(requestText(reqs[1]), want) {
		t.Fatalf("queued prompt not in the second request:\n%s", requestText(reqs[1]))
	}
	// Placement: a user message after the round's tool result.
	resIdx, qIdx := -1, -1
	for i, m := range reqs[1].Messages {
		for _, blk := range m.Blocks {
			switch v := blk.(type) {
			case providers.ToolResultBlock:
				if v.CallID == "c1" {
					resIdx = i
				}
			case providers.TextBlock:
				if strings.Contains(v.Text, want) {
					qIdx = i
					if m.Role != providers.RoleUser || !strings.HasPrefix(v.Text, "<system-reminder>\n") ||
						!strings.HasSuffix(v.Text, "Address the message above as you continue this turn.\n</system-reminder>") {
						t.Fatalf("wrapper = %q (role %s)", v.Text, m.Role)
					}
				}
			}
		}
	}
	if resIdx < 0 || qIdx < resIdx {
		t.Fatalf("tool result at %d, queued prompt at %d", resIdx, qIdx)
	}
	// The turn went on: the third request still carries it (once).
	if n := strings.Count(requestText(reqs[2]), "spawn 7 reviewers later"); n != 1 {
		t.Fatalf("third request has the prompt %d times", n)
	}

	got, err := e.c.TurnGet(ctx(t), e.sid, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "CANCELLED" || got.Error != "delivered_mid_turn" || got.Metadata["delivered_to"] != turnID {
		t.Fatalf("queued turn after delivery = %+v", got)
	}
	queued, err := e.c.TurnQueueList(ctx(t), e.sid)
	if err != nil || len(queued) != 0 {
		t.Fatalf("queue = %+v, %v", queued, err)
	}
	var types []string
	var delivered map[string]any
	for _, it := range e.items(t, false) {
		types = append(types, it.Type)
		if it.Type == "user_message" && it.TurnID == turnID && strings.Contains(string(it.Content), "spawn 7") {
			_ = json.Unmarshal(it.Content, &delivered)
		}
	}
	if !strings.Contains(strings.Join(types, ","), "tool_result,user_message,tool_call,tool_result,assistant_message") {
		t.Fatalf("items = %v", types)
	}
	if delivered["text"] != "spawn 7 reviewers later" || delivered["delivered"] != "mid_turn" || delivered["queued_turn_id"] != q.ID {
		t.Fatalf("delivered item = %v", delivered)
	}
	if evs := e.events(t, e.sid); !contains(evs, "turn.queued_delivered") {
		t.Fatalf("events = %v", evs)
	}
}

// A prompt submitted with delivery "turn_end" (a slash command's prompt)
// waits for the turn to end and runs as its own turn, unwrapped.
func TestL3QueuedTurnEndWaitsForTurn(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "c1", Name: "write_file", Args: writeArgs("a.txt", "one")}}},
		fake.TextStep{Chunks: []string{"first done"}},
		fake.TextStep{Chunks: []string{"second done"}},
	)
	turnID := e.submit(t, "start the work")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "/review output", client.SubmitOptions{Queue: true, Delivery: "turn_end"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnSubmitWith(ctx(t), e.sid, "x", client.SubmitOptions{Queue: true, Delivery: "bogus"}); rpcCode(err) != -32602 {
		t.Fatalf("bad delivery err = %v", err)
	}
	f.Release("g1")
	e.wait(t, turnID, "COMPLETED")
	e.wait(t, q.ID, "COMPLETED")
	reqs := f.Requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if strings.Contains(requestText(reqs[1]), "/review output") {
		t.Fatal("turn_end prompt delivered mid-turn")
	}
	last := requestText(reqs[2])
	if !strings.Contains(last, "/review output") || strings.Contains(last, "while you were working") {
		t.Fatalf("third request:\n%s", last)
	}
}

// A turn whose response has no tool calls ends before any boundary: the
// queued prompt runs as the next turn, as before.
func TestL3QueuedPromptAfterTextOnlyTurn(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", Text: []string{"just text"}},
		fake.TextStep{Chunks: []string{"next"}},
	)
	turnID := e.submit(t, "hello")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "and then this", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	f.Release("g1")
	e.wait(t, turnID, "COMPLETED")
	e.wait(t, q.ID, "COMPLETED")
	if reqs := f.Requests(); len(reqs) != 2 || strings.Contains(requestText(reqs[1]), "while you were working") {
		t.Fatalf("requests = %d", len(reqs))
	}
}
