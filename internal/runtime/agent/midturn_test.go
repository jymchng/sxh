package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// The wrapper of a prompt delivered mid-turn is Claude Code's
// (composer-keys.md §9.3) with the product name changed.
func TestMidTurnText(t *testing.T) {
	got := MidTurnText("spawn 7 reviewers later")
	want := "<system-reminder>\nThe user sent a new message while you were working:\nspawn 7 reviewers later\n\n" +
		"This is how sxh surfaces messages the user sends mid-turn — within the running turn, often alongside " +
		"the next tool result, rather than as a separate conversation turn. Address the message above as you " +
		"continue this turn.\n</system-reminder>"
	if got != want {
		t.Fatalf("MidTurnText =\n%q\nwant\n%q", got, want)
	}
	m := MidTurnMessage("x")
	if m.Role != providers.RoleUser || len(m.Blocks) != 1 {
		t.Fatalf("message = %+v", m)
	}
}

// History rebuilt from storage wraps a delivered prompt the way the live
// boundary sent it, after the tool results, and leaves plain prompts
// alone.
func TestHistoryWrapsMidTurnPrompt(t *testing.T) {
	mk := func(typ conversation.ItemType, v map[string]any) conversation.Item {
		raw, _ := json.Marshal(v)
		it, err := conversation.New("s", "t", typ, raw)
		if err != nil {
			t.Fatal(err)
		}
		return *it
	}
	items := []conversation.Item{
		mk(conversation.UserMessage, map[string]any{"text": "start"}),
		mk(conversation.ToolCall, map[string]any{"call_id": "c1", "name": "Read", "arguments": map[string]any{}}),
		mk(conversation.ToolResult, map[string]any{"call_id": "c1", "output": "ok"}),
		mk(conversation.UserMessage, map[string]any{"text": "later", "delivered": "mid_turn", "queued_turn_id": "trn_q"}),
		mk(conversation.Context, map[string]any{"text": "hook context"}),
	}
	msgs := HistoryToMessages(items)
	if len(msgs) != 4 {
		t.Fatalf("messages = %d: %+v", len(msgs), msgs)
	}
	if txt := msgs[0].Blocks[0].(providers.TextBlock).Text; txt != "start" {
		t.Fatalf("plain prompt = %q", txt)
	}
	if msgs[2].Role != providers.RoleTool {
		t.Fatalf("message 2 role = %s", msgs[2].Role)
	}
	last := msgs[3]
	if last.Role != providers.RoleUser || len(last.Blocks) != 2 {
		t.Fatalf("delivered message = %+v", last)
	}
	if txt := last.Blocks[0].(providers.TextBlock).Text; txt != MidTurnText("later") {
		t.Fatalf("delivered text = %q", txt)
	}
	if txt := last.Blocks[1].(providers.TextBlock).Text; !strings.Contains(txt, "hook context") {
		t.Fatalf("context block = %q", txt)
	}
}

func TestImagesSavedNote(t *testing.T) {
	if ImagesSavedNote(nil) != "" {
		t.Fatal("note without paths")
	}
	one := ImagesSavedNote([]string{"/a.png"})
	if one != `The attached image is also saved at "/a.png". Use this file path only if a task needs the image file itself (for example, copying it into a file you are creating) — the image is already visible to you, so do not read the file just to view it.` {
		t.Fatalf("one: %q", one)
	}
	two := ImagesSavedNote([]string{"/a.png", "/b.png"})
	if two != `The 2 attached images, in display order, are also saved at "/a.png" "/b.png". Use these file paths only if a task needs the image files themselves (for example, copying them into a file you are creating) — the images are already visible to you, so do not read the files just to view them.` {
		t.Fatalf("two: %q", two)
	}
	if ImageSourceText("/t/images/3.png") != "[Image: source: /t/images/3.png]" {
		t.Fatal("source text")
	}
}
