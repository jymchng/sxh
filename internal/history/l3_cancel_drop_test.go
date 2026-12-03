package history_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// Owner decision 2026-12-03 (Claude Code parity, COMP-32): a user turn
// cancelled before any output is dropped from the conversation. L3: a
// real daemon over the socket with the scripted fake provider.
func TestL3CancelBeforeOutputDropsPrompt(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"first answer"}})
	e.run(t, "keep me")

	// The model call is parked before its first chunk: nothing streamed.
	f.SetScript(&fake.Script{Steps: []fake.ScriptStep{{Text: []string{"never"}, Hold: "g"}}})
	dropped := e.submit(t, "drop me")
	if err := f.WaitHeld(ctx(t), "g"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx(t), e.sid, dropped); err != nil {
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
	rewound := e.rewoundPayload(t)
	if rewound["reason"] != "cancelled_before_output" || rewound["to_turn_id"] != dropped || rewound["by"] != "sxh-daemon" {
		t.Fatalf("session.rewound = %v", rewound)
	}

	// The next request does not carry the dropped prompt.
	f.SetSteps(fake.TextStep{Chunks: []string{"second answer"}})
	e.run(t, "next")
	reqs := f.Requests()
	for _, m := range reqs[len(reqs)-1].Messages {
		if strings.Contains(m.Text(), "drop me") {
			t.Fatalf("the dropped prompt reached the model: %+v", reqs[len(reqs)-1].Messages)
		}
	}
	if !strings.Contains(reqs[len(reqs)-1].Messages[0].Text(), "keep me") {
		t.Fatalf("earlier history lost: %+v", reqs[len(reqs)-1].Messages)
	}
}

// session.unrewind brings a dropped prompt back while nothing newer was
// added.
func TestL3CancelDropUnrewind(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetScript(&fake.Script{Steps: []fake.ScriptStep{{Text: []string{"never"}, Hold: "g"}}})
	dropped := e.submit(t, "drop me")
	if err := f.WaitHeld(ctx(t), "g"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx(t), e.sid, dropped); err != nil {
		t.Fatal(err)
	}
	e.wait(t, dropped, "CANCELLED")
	f.ReleaseAll()
	if len(e.items(t, false)) != 0 {
		t.Fatalf("items left: %+v", e.items(t, false))
	}
	n, err := e.c.SessionUnrewind(ctx(t), e.sid, e.rewoundPayload(t)["rewind_id"].(string))
	if err != nil || n != 1 || len(e.items(t, false)) != 1 {
		t.Fatalf("unrewind = %d, %v; items %+v", n, err, e.items(t, false))
	}
}

// A turn that streamed output, or produced items, keeps its prompt.
func TestL3CancelAfterOutputKeepsPrompt(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	// One chunk streams, then the stream parks.
	f.SetScript(&fake.Script{Steps: []fake.ScriptStep{{Text: []string{"partial ", "rest"}, Hold: "g", HoldAt: 1}}})
	spoke := e.submit(t, "streamed")
	if err := f.WaitHeld(ctx(t), "g"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx(t), e.sid, spoke); err != nil {
		t.Fatal(err)
	}
	e.wait(t, spoke, "CANCELLED")
	f.ReleaseAll()

	// A shell call waits for approval (the L3 setup asks for it): the
	// turn has a tool_call item.
	f.SetSteps(fake.ToolCallStep{CallID: "s1", Tool: "execute_shell", Args: json.RawMessage(`{"command":"echo hi"}`)})
	called := e.submit(t, "tool call")
	e.wait(t, called, "WAITING_FOR_APPROVAL")
	if _, err := e.c.TurnCancel(ctx(t), e.sid, called); err != nil {
		t.Fatal(err)
	}
	e.wait(t, called, "CANCELLED")

	seen := map[string]bool{}
	for _, it := range e.items(t, false) {
		seen[it.TurnID] = true
	}
	if !seen[spoke] || !seen[called] {
		t.Fatalf("a cancelled turn with output lost its items: streamed %v, tool call %v", seen[spoke], seen[called])
	}
	for _, typ := range e.events(t, e.sid) {
		if typ == "session.rewound" {
			t.Fatal("session.rewound for a turn with output")
		}
	}
}

func (e *env) rewoundPayload(t *testing.T) map[string]any {
	t.Helper()
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Type == "session.rewound" {
			var p map[string]any
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				t.Fatal(err)
			}
			return p
		}
	}
	t.Fatal("no session.rewound event")
	return nil
}
