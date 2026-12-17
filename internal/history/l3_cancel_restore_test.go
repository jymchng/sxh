package history_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// cancelScript: "first" is answered; "drop me" and "keep me" park
// before their first chunk; "tool" calls a tool, then parks.
func cancelScript() *fake.Script {
	return &fake.Script{Rules: []fake.Rule{
		{Name: "first", Match: "^first$", Steps: []fake.ScriptStep{{Text: []string{"first answer"}}}},
		{Name: "drop", Match: "^drop me$", Steps: []fake.ScriptStep{{Text: []string{"never"}, Hold: "drop"}}},
		{Name: "keep", Match: "^keep me$", Steps: []fake.ScriptStep{{Text: []string{"never"}, Hold: "keep"}}},
		{Name: "tool", Match: "^tool$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: json.RawMessage(`{"path":"nope.txt"}`)}}},
			{Text: []string{"never"}, Hold: "tool"},
		}},
		{Name: "next", Match: "^next$", Steps: []fake.ScriptStep{{Text: []string{"second answer"}}}},
	}}
}

func (e *env) rewound(t *testing.T) []map[string]any {
	t.Helper()
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, ev := range evs {
		if ev.Type == "session.rewound" {
			var p map[string]any
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				t.Fatal(err)
			}
			out = append(out, p)
		}
	}
	return out
}

// COMP-32, as Claude Code's auto_restore_cancel: a user's turn cancelled
// before any output, by a client that puts the prompt back into its
// input (turn.cancel {restore_prompt: true}), leaves the conversation:
// session.rewound {reason: "cancelled_before_output"} follows
// turn.cancelled, the next request does not carry the prompt, and
// session.unrewind brings it back. L3: a real daemon over the socket
// with the scripted fake provider.
func TestL3CancelBeforeOutputDropsPrompt(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetScript(cancelScript())
	if caps, err := e.c.Capabilities(ctx(t)); err != nil || !caps.Has("cancel_drops_prompt") {
		t.Fatalf("cancel_drops_prompt is not advertised (%v)", err)
	}
	e.run(t, "first")

	dropped := e.submit(t, "drop me")
	if err := f.WaitHeld(ctx(t), "drop"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancelRestoring(ctx(t), e.sid, dropped); err != nil {
		t.Fatal(err)
	}
	e.wait(t, dropped, "CANCELLED")
	f.ReleaseAll()

	for _, it := range e.items(t, false) {
		if it.TurnID == dropped {
			t.Fatalf("the cancelled prompt is still visible: %s %s", it.Type, it.Content)
		}
	}
	hidden := 0
	for _, it := range e.items(t, true) {
		if it.TurnID == dropped && it.Rewound && strings.Contains(string(it.Content), "drop me") {
			hidden++
		}
	}
	if hidden != 1 {
		t.Fatalf("hidden prompt items = %d, want 1", hidden)
	}
	// Hidden: the prompt and the "[Request interrupted by user]" record
	// of the stop (docs/protocol/turns.md §9.1).
	rw := e.rewound(t)
	if len(rw) != 1 || rw[0]["reason"] != "cancelled_before_output" || rw[0]["to_turn_id"] != dropped ||
		rw[0]["position"] != "before" || rw[0]["mode"] != "conversation" || rw[0]["items_hidden"] != float64(2) || rw[0]["by"] == "" {
		t.Fatalf("session.rewound = %v", rw)
	}
	// turn.cancelled comes first.
	var order []string
	for _, typ := range e.events(t, e.sid) {
		if typ == "turn.cancelled" || typ == "session.rewound" {
			order = append(order, typ)
		}
	}
	if strings.Join(order, ",") != "turn.cancelled,session.rewound" {
		t.Fatalf("event order %v", order)
	}

	// The next request does not carry the dropped prompt.
	e.run(t, "next")
	reqs := f.Requests()
	sent, _ := json.Marshal(reqs[len(reqs)-1].Messages)
	if strings.Contains(string(sent), "drop me") || !strings.Contains(string(sent), "first answer") {
		t.Fatalf("the request after the drop: %s", sent)
	}
}

// session.unrewind brings a dropped prompt back while nothing newer was
// added.
func TestL3CancelRestoreUnrewind(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetScript(cancelScript())
	dropped := e.submit(t, "drop me")
	if err := f.WaitHeld(ctx(t), "drop"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancelRestoring(ctx(t), e.sid, dropped); err != nil {
		t.Fatal(err)
	}
	e.wait(t, dropped, "CANCELLED")
	f.ReleaseAll()
	if left := e.items(t, false); len(left) != 0 {
		var types []string
		for _, it := range left {
			types = append(types, it.Type)
		}
		t.Fatalf("items left: %v", types)
	}
	rw := e.rewound(t)
	if len(rw) != 1 {
		t.Fatalf("session.rewound events: %v", rw)
	}
	n, err := e.c.SessionUnrewind(ctx(t), e.sid, rw[0]["rewind_id"].(string))
	// The prompt and what the first turn brought with it (the session's
	// api_system rows) are back.
	back := e.items(t, false)
	if err != nil || n < 1 || int64(len(back)) != n || rw[0]["items_hidden"] != float64(n) {
		t.Fatalf("unrewind = %d, %v; items %d; hidden %v", n, err, len(back), rw[0]["items_hidden"])
	}
	prompt := false
	for _, it := range back {
		prompt = prompt || (it.Type == "user_message" && strings.Contains(string(it.Content), "drop me"))
	}
	if !prompt {
		t.Fatal("the prompt did not come back")
	}
}

// The prompt stays when the client does not restore it (a plain
// turn.cancel: the client's input was not empty, or it is not
// interactive), and when the turn produced something.
func TestL3CancelKeepsPrompt(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetScript(cancelScript())

	plain := e.submit(t, "keep me")
	if err := f.WaitHeld(ctx(t), "keep"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx(t), e.sid, plain); err != nil {
		t.Fatal(err)
	}
	e.wait(t, plain, "CANCELLED")
	// Only this gate: ReleaseAll would also open the tool turn's gate
	// below, and that turn could then complete before its cancel.
	f.Release("keep")

	// A turn with a tool call keeps its items even when the client asks.
	// It is cancelled while parked on its second step, after the call.
	called := e.submit(t, "tool")
	if err := f.WaitHeld(ctx(t), "tool"); err != nil {
		t.Fatal(err)
	}
	has := false
	for _, it := range e.items(t, false) {
		if it.TurnID == called && it.Type == "tool_call" {
			has = true
		}
	}
	if !has {
		t.Fatal("the tool call is not in the history")
	}
	if _, err := e.c.TurnCancelRestoring(ctx(t), e.sid, called); err != nil {
		t.Fatal(err)
	}
	e.wait(t, called, "CANCELLED")
	f.ReleaseAll()

	seen := map[string]bool{}
	for _, it := range e.items(t, false) {
		seen[it.TurnID] = true
	}
	if !seen[plain] || !seen[called] {
		t.Fatalf("a kept turn lost its items: plain cancel %v, tool call %v", seen[plain], seen[called])
	}
	if rw := e.rewound(t); len(rw) != 0 {
		t.Fatalf("session.rewound for a kept turn: %v", rw)
	}
}
