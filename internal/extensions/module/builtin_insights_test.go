package extmodule

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
)

func TestInsightsMessages(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	item := func(sec int, turnID string, typ conversation.ItemType, content string) *conversation.Item {
		return &conversation.Item{TurnID: turnID, Type: typ, Content: json.RawMessage(content), CreatedAt: t0.Add(time.Duration(sec) * time.Second)}
	}
	items := []*conversation.Item{
		item(0, "t1", conversation.UserMessage, `{"text":"fix it"}`),
		item(1, "t1", conversation.AssistantMessage, `{"text":"ok"}`),
		item(2, "t1", conversation.ToolCall, `{"call_id":"c1","name":"Bash","arguments":{"command":"ls"}}`),
		item(3, "t1", conversation.ToolResult, `{"call_id":"c1","output":"Exit code 1","is_error":true}`),
		item(4, "t2", conversation.UserMessage, `{"text":"again"}`),
		item(5, "t3", conversation.Compaction, `{"summary":"earlier work"}`),
		item(6, "t3", conversation.Context, `{"text":"[Request interrupted by user for tool use]\n","source":"interrupt"}`),
	}
	done := t0.Add(4500 * time.Millisecond)
	turns := []*turn.Turn{{ID: "t2", Status: turn.Cancelled, CompletedAt: &done}}
	got := insightsMessages(items, turns)
	want := []struct{ role, text string }{
		{"user", "fix it"}, {"assistant", "ok"}, {"assistant", ""}, {"user", ""},
		{"user", "again"}, {"user", "[Request interrupted by user]"}, {"user", "earlier work"},
		{"user", "[Request interrupted by user for tool use]\n"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d messages: %+v", len(got), got)
	}
	for i, w := range want {
		text := ""
		if len(got[i].Texts) > 0 {
			text = got[i].Texts[0]
		}
		if got[i].Role != w.role || text != w.text {
			t.Errorf("message %d: %s %q, want %s %q", i, got[i].Role, text, w.role, w.text)
		}
	}
	if got[2].ToolUses[0].Name != "Bash" || got[2].ToolUses[0].Input["command"] != "ls" {
		t.Errorf("tool use: %+v", got[2].ToolUses)
	}
	if r := got[3].ToolResults[0]; !r.IsError || r.Content != "Exit code 1" {
		t.Errorf("tool result: %+v", r)
	}
	if !got[6].CompactSummary {
		t.Error("compaction summary not marked")
	}
}
