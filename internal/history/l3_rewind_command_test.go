package history_test

import (
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// Claude Code 2.1.358's rewind list offers a local command that is
// kept as a user message (/export, /effort, /clear): going back to
// before it hides it and everything after. Its record belongs to no
// turn (live, 2026-12-28).
func TestRewindToBeforeALocalCommand(t *testing.T) {
	e := setup(t, daemontest.Options{})
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"a"}}, fake.TextStep{Chunks: []string{"b"}})
	e.run(t, "one")
	var rec struct {
		ItemID string `json:"item_id"`
	}
	if err := e.c.Do(ctx(t), "session.record_local_command", map[string]any{
		"session_id": e.sid, "command": "export", "args": "x.txt", "stdout": "Conversation exported to x.txt",
	}, &rec); err != nil || rec.ItemID == "" {
		t.Fatalf("record: %+v %v", rec, err)
	}
	e.run(t, "two")
	before := len(e.items(t, false))
	var res struct {
		ToTurnID    string `json:"to_turn_id"`
		Prompt      string `json:"prompt"`
		ItemsHidden int    `json:"items_hidden"`
	}
	if err := e.c.Do(ctx(t), "session.rewind", map[string]any{
		"session_id": e.sid, "to_item_id": rec.ItemID, "mode": "conversation", "position": "before",
	}, &res); err != nil {
		t.Fatalf("rewind to before the command: %v", err)
	}
	if res.ToTurnID != "" || res.Prompt != "" {
		t.Fatalf("the result names a turn or a prompt: %+v", res)
	}
	left := e.items(t, false)
	if len(left) >= before {
		t.Fatalf("nothing was hidden: %d items before, %d after", before, len(left))
	}
	for _, it := range left {
		if it.ID == rec.ItemID || it.Type == "local_command" {
			t.Fatalf("the command's record is still visible: %+v", it)
		}
	}
	if n := len(left); n == 0 || left[n-1].Type != "assistant_message" {
		t.Fatalf("the first answer is not the last item: %+v", left)
	}
}
