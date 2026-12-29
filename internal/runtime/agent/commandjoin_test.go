package agent

import (
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// A command's prompt joins the user message before it, and every text
// of that message then ends in a newline (Claude Code 2.1.358, live,
// probe auto-tui-goal: "/goal clear" with no goal, then "/loop": the
// record "…<command-args>clear</command-args>\n", its output
// "<local-command-stdout>No goal set</local-command-stdout>\n", the
// command message and the prompt in one user message).
func TestCommandPromptJoinEndsEveryText(t *testing.T) {
	g := &histGen{}
	record := conversation.ItemType("test_record")
	mappers := map[conversation.ItemType]ItemMapper{record: func(conversation.Item) ([]providers.Message, bool) {
		return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
			providers.TextBlock{Text: "<command-name>/goal</command-name>"}, providers.TextBlock{Text: "<local-command-stdout>No goal set</local-command-stdout>"}}}}, true
	}}
	items := []conversation.Item{
		g.item(conversation.UserMessage, map[string]any{"text": "go"}),
		g.item(conversation.AssistantMessage, map[string]any{"text": "ok"}),
		g.item(record, map[string]any{}),
		g.item(conversation.Context, map[string]any{"text": "<command-message>loop</command-message>", "source": ContextSourceCommand}),
		g.item(conversation.Context, map[string]any{"text": "# /loop", "source": ContextSourceCommand}),
	}
	msgs := HistoryToMessagesWith(items, mappers)
	last := msgs[len(msgs)-1]
	var got []string
	for _, b := range last.Blocks {
		got = append(got, b.(providers.TextBlock).Text)
	}
	want := []string{"<command-name>/goal</command-name>\n", "<local-command-stdout>No goal set</local-command-stdout>\n", "<command-message>loop</command-message>\n", "# /loop"}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("text %d: %q, want %q (all: %q)", i, got[i], want[i], got)
		}
	}
}
