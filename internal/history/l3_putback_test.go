package history_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

func (e *env) payloads(t *testing.T, typ string) []map[string]any {
	t.Helper()
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, ev := range evs {
		if ev.Type == typ {
			var p map[string]any
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				t.Fatal(err)
			}
			out = append(out, p)
		}
	}
	return out
}

// Put back on interrupt (docs/protocol/turns.md §9.3; Claude Code
// 2.1.351 interrupt_requeue_taken_v1, captures cc-2.1.351/sdkctl
// sdk3-rq3): a prompt the running turn took mid-turn goes back to the
// queue when the turn is cancelled with put_back before the model
// answered it. Its item leaves the conversation, a new queued turn
// carries it ahead of the queue and starts alone, and the model sees
// the prompt once, after the interrupt record.
func TestL3PutBackOnInterrupt(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	if caps, err := e.c.Capabilities(ctx(t)); err != nil || !caps.Has("cancel_put_back") || !caps.Has("model_requesting") {
		t.Fatalf("cancel_put_back and model_requesting are not advertised (%v)", err)
	}
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Write", Args: writeArgs("a.txt", "one")}}},
		fake.ScriptStep{Hold: "g2", Text: []string{"never"}},
		fake.TextStep{Chunks: []string{"put back answer"}},
		fake.TextStep{Chunks: []string{"later answer"}},
	)
	turnID := e.submit(t, "start the work")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "second thought", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	f.Release("g1")
	// The second request carries the prompt and parks before its answer.
	if err := f.WaitHeld(ctx(t), "g2"); err != nil {
		t.Fatal(err)
	}
	later, err := e.c.TurnSubmitWith(ctx(t), e.sid, "later", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx(t), "turn.cancel", map[string]any{"session_id": e.sid, "turn_id": turnID, "put_back": q.ID}, nil); err != nil {
		t.Fatal(err)
	}
	e.wait(t, turnID, "CANCELLED")
	f.ReleaseAll()

	back := e.payloads(t, "turn.queued_put_back")
	if len(back) != 1 || back[0]["turn_id"] != turnID || back[0]["from_turn_id"] != q.ID || back[0]["input"] != "second thought" {
		t.Fatalf("turn.queued_put_back = %v", back)
	}
	next, _ := back[0]["queued_turn_id"].(string)
	itemID, _ := back[0]["item_id"].(string)
	if next == "" || next == q.ID || itemID == "" {
		t.Fatalf("turn.queued_put_back = %v", back)
	}
	e.wait(t, next, "COMPLETED")
	e.wait(t, later.ID, "COMPLETED")

	// The new turn's turn.queued and the move, then turn.cancelled.
	var order []string
	for _, typ := range e.events(t, e.sid) {
		if typ == "turn.cancelled" || typ == "turn.queued" || typ == "turn.queued_put_back" {
			order = append(order, typ)
		}
	}
	if n := len(order); n < 3 || strings.Join(order[n-3:], ",") != "turn.queued,turn.queued_put_back,turn.cancelled" {
		t.Fatalf("event order %v", order)
	}
	got, err := e.c.TurnGet(ctx(t), e.sid, next)
	if err != nil || got.Input != "second thought" || got.Metadata["put_back_from"] != q.ID {
		t.Fatalf("the new turn = %+v (%v)", got, err)
	}
	if old, err := e.c.TurnGet(ctx(t), e.sid, q.ID); err != nil || old.Metadata["put_back_to"] != next {
		t.Fatalf("the delivered turn = %+v (%v)", old, err)
	}

	// The prompt's item left the stopped turn; the interrupt record stays.
	interrupt := false
	for _, it := range e.items(t, false) {
		if it.TurnID == turnID && it.Type == "user_message" && strings.Contains(string(it.Content), "second thought") {
			t.Fatalf("the prompt put back is still in the stopped turn: %s", it.Content)
		}
		if it.TurnID == turnID && it.Type == "context" && strings.Contains(string(it.Content), "[Request interrupted by user]") {
			interrupt = true
		}
	}
	if !interrupt {
		t.Fatal("the interrupt record is gone")
	}
	hidden := 0
	for _, it := range e.items(t, true) {
		if it.ID == itemID && it.Rewound {
			hidden++
		}
	}
	if hidden != 1 {
		t.Fatalf("hidden prompt items = %d, want 1", hidden)
	}

	// The model saw it wrapped in the stopped turn's request, then once,
	// plain, after the interrupt record, in a turn of its own: "later"
	// did not join that turn's start.
	reqs := f.Requests()
	if len(reqs) != 4 {
		t.Fatalf("requests = %d, want 4", len(reqs))
	}
	if !strings.Contains(requestText(reqs[1]), "The user sent a new message while you were working:\nsecond thought\n") {
		t.Fatalf("the stopped turn's second request:\n%s", requestText(reqs[1]))
	}
	third := requestText(reqs[2])
	if strings.Count(third, "second thought") != 1 || strings.Contains(third, "while you were working") ||
		!strings.Contains(third, "[Request interrupted by user]") || strings.Contains(third, "later") {
		t.Fatalf("the request of the prompt put back:\n%s", third)
	}
	if !strings.Contains(requestText(reqs[3]), "later") {
		t.Fatalf("the request of the prompt queued behind it:\n%s", requestText(reqs[3]))
	}
}

// Nothing is put back when the named turn was not taken by the
// cancelled turn, or when the model answered the prompt before the
// cancel: the cancel is a plain interrupt.
func TestL3PutBackNeedsAnUnansweredDelivery(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Write", Args: writeArgs("a.txt", "one")}}},
		fake.ScriptStep{ToolCalls: []fake.ToolCall{{ID: "c2", Name: "Write", Args: writeArgs("b.txt", "two")}}},
		fake.ScriptStep{Hold: "g3", Text: []string{"never"}},
		fake.ScriptStep{Hold: "g4", Text: []string{"never"}},
	)
	turnID := e.submit(t, "start the work")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "second thought", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	f.Release("g1")
	// The model answered the prompt with a tool call; the third request
	// parks.
	if err := f.WaitHeld(ctx(t), "g3"); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx(t), "turn.cancel", map[string]any{"session_id": e.sid, "turn_id": turnID, "put_back": q.ID}, nil); err != nil {
		t.Fatal(err)
	}
	e.wait(t, turnID, "CANCELLED")
	if back := e.payloads(t, "turn.queued_put_back"); len(back) != 0 {
		t.Fatalf("an answered prompt was put back: %v", back)
	}
	if queued, err := e.c.TurnQueueList(ctx(t), e.sid); err != nil || len(queued) != 0 {
		t.Fatalf("queue = %+v, %v", queued, err)
	}
	// A turn that took nothing: put_back names a stranger.
	other := e.submit(t, "another")
	if err := f.WaitHeld(ctx(t), "g4"); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx(t), "turn.cancel", map[string]any{"session_id": e.sid, "turn_id": other, "put_back": q.ID}, nil); err != nil {
		t.Fatal(err)
	}
	e.wait(t, other, "CANCELLED")
	f.ReleaseAll()
	if back := e.payloads(t, "turn.queued_put_back"); len(back) != 0 {
		t.Fatalf("a prompt of another turn was put back: %v", back)
	}
}

// In a print session (sxh -p) the queued prompts that start a turn
// together reach the model as one text, a line each, as Claude Code
// 2.1.351's print mode sends them (captures cc-2.1.351/sdkctl sdk3-join:
// "probe b two\nprobe c three"); turn.started names the joined turns.
func TestL3PrintQueuedPromptsStartAsOneText(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	// Session settings of this kind take the approver role.
	apr := e.d.Client(t)
	if _, err := apr.SessionAttach(ctx(t), e.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if err := apr.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid, "mcp_non_interactive": "true"}, nil); err != nil {
		t.Fatal(err)
	}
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
	f.Release("g1")
	e.wait(t, turnID, "COMPLETED")
	e.wait(t, q1.ID, "COMPLETED")
	e.wait(t, q2.ID, "CANCELLED")

	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if text := requestText(reqs[1]); !strings.Contains(text, "queued one: say C\nqueued two: say D") {
		t.Fatalf("second request:\n%s", text)
	}
	last := reqs[1].Messages[len(reqs[1].Messages)-1]
	if len(last.Blocks) != 1 {
		t.Fatalf("the joined prompts are %d blocks, want one text", len(last.Blocks))
	}
	var joined []any
	for _, p := range e.payloads(t, "turn.started") {
		if p["turn_id"] == q1.ID {
			joined, _ = p["joined"].([]any)
		}
	}
	if len(joined) != 1 || joined[0] != q2.ID {
		t.Fatalf("turn.started joined = %v", joined)
	}
}
