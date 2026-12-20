package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// A joining item's user message (a local command record) and the user
// messages after it go as one user message, every block before the
// prompt ending in a newline (Claude Code 2.1.351, parity
// model/switch.tui); a lead reminder (the unknown slash command note)
// opens the prompt's message without one.
func TestHistoryJoinsRecordsWithThePrompt(t *testing.T) {
	const rec conversation.ItemType = "test_record"
	conversation.RegisterItemType(rec)
	RegisterJoiningType(rec)
	mappers := map[conversation.ItemType]ItemMapper{rec: func(it conversation.Item) ([]providers.Message, bool) {
		var c struct{ Name string }
		_ = it.Decode(&c)
		return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
			providers.TextBlock{Text: "CAVEAT"}, providers.TextBlock{Text: "CMD " + c.Name}, providers.TextBlock{Text: "OUT"}}}}, true
	}}
	item := func(typ conversation.ItemType, v any) conversation.Item {
		raw, _ := json.Marshal(v)
		it, err := conversation.New("s", "t", typ, raw)
		if err != nil {
			t.Fatal(err)
		}
		return *it
	}
	texts := func(msgs []providers.Message) []string {
		var out []string
		for _, m := range msgs {
			var bs []string
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.TextBlock); ok {
					bs = append(bs, tb.Text)
				}
			}
			out = append(out, string(m.Role)+":"+strings.Join(bs, "|"))
		}
		return out
	}
	items := []conversation.Item{
		item(rec, map[string]any{"Name": "a"}), item(rec, map[string]any{"Name": "b"}),
		item(conversation.UserMessage, map[string]any{"text": "prompt", "lead_reminders": []string{"NOTE"}}),
		item(conversation.AssistantMessage, map[string]any{"text": "answer"}),
		item(rec, map[string]any{"Name": "c"}),
		item(conversation.UserMessage, map[string]any{"text": "again"}),
	}
	got := texts(HistoryToMessagesWith(items, mappers))
	want := []string{
		"user:CAVEAT\n|CMD a\n|OUT\n|CAVEAT\n|CMD b\n|OUT\n|NOTE|prompt",
		"assistant:answer",
		"user:CAVEAT\n|CMD c\n|OUT\n|again",
	}
	if strings.Join(got, "\n#\n") != strings.Join(want, "\n#\n") {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
	// The cache carries the join on when the prompt comes later.
	var c MessageCache
	first, _ := c.Map(items[:1], mappers)
	if got := texts(first); len(got) != 1 || got[0] != "user:CAVEAT|CMD a|OUT" {
		t.Fatalf("record alone = %q", got)
	}
	if got := texts(mustMap(&c, items, mappers)); strings.Join(got, "\n#\n") != strings.Join(want, "\n#\n") {
		t.Fatalf("cached: got\n%q\nwant\n%q", got, want)
	}
	if got := texts(first); got[0] != "user:CAVEAT|CMD a|OUT" {
		t.Fatalf("a copy handed out changed: %q", got)
	}
}

func mustMap(c *MessageCache, items []conversation.Item, mappers map[conversation.ItemType]ItemMapper) []providers.Message {
	msgs, _ := c.Map(items, mappers)
	return msgs
}
