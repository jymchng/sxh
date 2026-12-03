package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// deliverMidTurn emits what the daemon commits when the running turn
// takes a queued prompt (docs/protocol/turns.md "Mid-turn delivery").
func deliverMidTurn(f *fixture, running, queued, text string, seq int64) {
	user := f.ev("message.created", map[string]any{"item_id": "it-" + queued, "turn_id": running, "type": state.ItemUser})
	user.Item = item("it-"+queued, running, state.ItemUser, seq, map[string]any{"text": text, "delivered": "mid_turn", "queued_turn_id": queued})
	end := f.ev("turn.cancelled", map[string]any{"turn_id": queued, "status": state.TurnCancelled, "error": "delivered_mid_turn"})
	got := f.ev("turn.queued_delivered", map[string]any{"turn_id": running, "queued_turn_id": queued, "item_id": "it-" + queued,
		"input": text, "delivered": "mid_turn"})
	f.emit(user, end, got)
}

// COMP-31: a queued prompt the running turn took leaves the queue view and
// shows in the transcript as the user's message, while the turn runs on.
func TestMidTurnDeliveryMovesQueuedPrompt(t *testing.T) {
	f, _ := queueFixture(t, false, "queue_mid_turn")
	if f.m.queuedCount() != 2 {
		t.Fatalf("queued = %d", f.m.queuedCount())
	}
	deliverMidTurn(f, "t1", "q1", "fix a", 5)
	if f.m.queuedCount() != 1 {
		t.Fatalf("queued after delivery = %d", f.m.queuedCount())
	}
	if f.m.s.ActiveTurn() == nil || f.m.s.ActiveTurn().ID != "t1" {
		t.Fatal("the running turn must go on")
	}
	scr := f.screen()
	if !strings.Contains(scr, f.m.g.Prompt+" fix a") {
		t.Fatalf("delivered prompt not in the transcript:\n%s", scr)
	}
	if strings.Count(scr, "fix a") != 1 || !strings.Contains(scr, "fix b") || !strings.Contains(scr, "Queued") {
		t.Fatalf("queue view after delivery:\n%s", scr)
	}
	// The model's wrapper never shows.
	if strings.Contains(scr, "while you were working") {
		t.Fatalf("wrapper shown:\n%s", scr)
	}
	// Up takes back only what is still queued.
	f.key("up")
	if got := f.m.comp.Value(); got != "fix b" {
		t.Fatalf("take-back after delivery = %q", got)
	}
	// The delivered turn is not "the last turn" of turn notifications.
	if lt := f.m.lastTurn(); lt == nil || lt.ID == "q1" {
		t.Fatalf("lastTurn = %+v", lt)
	}
	// The delivered prompt is in the prompt history like a typed one.
	found := false
	for _, e := range f.m.sessionPrompts() {
		found = found || e.Text == "fix a"
	}
	if !found {
		t.Fatal("delivered prompt missing from the prompt history")
	}
}

// A prompt a slash command produced waits for the end of the turn
// (delivery "turn_end"); a typed one does not.
func TestMidTurnCommandPromptsWaitForTurnEnd(t *testing.T) {
	f, _ := queueFixture(t, false, "queue_mid_turn")
	f.run(f.m.sendCommandPrompt("rendered /review prompt"), 0)
	f.typeText("typed while busy")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 2 {
		t.Fatalf("turn.submit calls = %+v", calls)
	}
	cmdOpts := calls[0].Args[2].(daemonlink.SubmitOptions)
	typedOpts := calls[1].Args[2].(daemonlink.SubmitOptions)
	if !cmdOpts.Queue || cmdOpts.Delivery != "turn_end" {
		t.Fatalf("command prompt options = %+v", cmdOpts)
	}
	if !typedOpts.Queue || typedOpts.Delivery != "" {
		t.Fatalf("typed prompt options = %+v", typedOpts)
	}
}

// Without the daemon feature the option is not sent.
func TestMidTurnDeliveryOptionNeedsFeature(t *testing.T) {
	f, _ := queueFixture(t, false)
	f.run(f.m.sendCommandPrompt("rendered prompt"), 0)
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[2].(daemonlink.SubmitOptions).Delivery != "" {
		t.Fatalf("turn.submit = %+v", calls)
	}
}

// COMP-30 with turn.send_now: Ctrl+X Ctrl+S queues the draft, then asks
// the daemon to send the queue now (no steering, no dequeue); the queued
// rows stay until the daemon delivers them. A "moved" report shows Claude
// Code's notice.
func TestSendNowUsesTurnSendNow(t *testing.T) {
	f, link := queueFixture(t, false, "queue_mid_turn", "turn_steer", "turn_send_now")
	link.on("turn.send_now", func(p map[string]any) (any, error) {
		return map[string]any{"outcome": "delivering", "turn_id": "t1", "queued_turn_ids": []string{"q1", "q2"}}, nil
	})
	f.typeText("and this too")
	f.key("ctrl+x")
	f.key("ctrl+s")
	calls := link.callsTo("turn.send_now")
	if len(calls) != 1 || calls[0].params["session_id"] != f.m.s.ID() || calls[0].params["interrupt"] != nil {
		t.Fatalf("turn.send_now = %+v", calls)
	}
	subs := link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[1] != "and this too" || !subs[0].Args[2].(daemonlink.SubmitOptions).Queue {
		t.Fatalf("draft not queued first: %+v", subs)
	}
	if n := len(link.callsTo("turn.steer")) + len(link.callsTo("turn.queue.remove")); n != 0 {
		t.Fatalf("steered or dequeued: %d calls", n)
	}
	if f.m.comp.Value() != "" {
		t.Fatalf("draft kept: %q", f.m.comp.Value())
	}
	f.emit(f.ev("turn.send_now", map[string]any{"turn_id": "t1", "outcome": "moved", "moved": 1, "call_ids": []string{"c1"}}))
	if got := f.toast(); got != "Moved 1 running tool call to the background without stopping it, so that round no longer waits for it." {
		t.Fatalf("toast = %q", got)
	}

	// Empty Enter (SXH_QUEUE_ENTER_SENDS) interrupts: {interrupt: true}.
	queueUI(f.m).enterSends = true
	f.key("enter")
	calls = link.callsTo("turn.send_now")
	if len(calls) != 2 || calls[1].params["interrupt"] != true {
		t.Fatalf("empty Enter turn.send_now = %+v", calls)
	}
}
