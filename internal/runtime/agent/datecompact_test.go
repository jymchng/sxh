package agent

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// OWN-122, COMPACT-29: the date told again after a compaction made in
// the middle of a turn stands right behind the summary, as a system
// message of its own; the listings stay after the last tool result
// (Claude Code 2.1.358, live, probes r3 and r7 and parity run
// autocompact/kept). With a prompt after the summary nothing moves.
func TestDateAfterCompaction(t *testing.T) {
	g := &histGen{}
	summary := func(conversation.Item) ([]providers.Message, bool) {
		return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "summary"}}}}, true
	}
	mappers := map[conversation.ItemType]ItemMapper{conversation.Compaction: summary}
	roles := func(msgs []providers.Message) string {
		var out []string
		for _, m := range msgs {
			out = append(out, string(m.Role)+":"+strings.SplitN(m.Text(), "\n", 2)[0])
		}
		return strings.Join(out, " | ")
	}
	call := g.item(conversation.AssistantMessage, map[string]any{"text": "working"})
	midTurn := []conversation.Item{
		g.item(conversation.UserMessage, map[string]any{"text": "old"}),
		g.item(conversation.Compaction, map[string]any{"summary": "s"}),
		call,
		g.item(conversation.APISystem, map[string]any{"kind": "deferred_tools", "text": "The tools"}),
		g.item(conversation.APISystem, map[string]any{"kind": "date", "text": "Today's date is 2026-12-29."}),
		g.item(conversation.APISystem, map[string]any{"kind": "environment", "text": "# Environment"}),
	}
	before := len(midTurn)
	got := roles(HistoryToMessagesWith(midTurn, mappers))
	if want := "user:old | user:summary | system:Today's date is 2026-12-29. | assistant:working | system:The tools"; got != want {
		t.Errorf("in the middle of a turn:\n%s\nwant\n%s", got, want)
	}
	if len(midTurn) != before || midTurn[2].ID != call.ID {
		t.Error("the items were changed")
	}
	// The cache maps the same order, also when the items come one by one.
	var cache MessageCache
	cache.Map(midTurn[:3], mappers)
	if msgs, _ := cache.Map(midTurn, mappers); roles(msgs) != got {
		t.Errorf("cached:\n%s\nwant\n%s", roles(msgs), got)
	}
	// The instruction files read again are no prompt: in the middle of a
	// turn with nothing kept all stays as stored (probe rf8).
	alone := []conversation.Item{
		g.item(conversation.Compaction, map[string]any{"summary": "s", "automatic": true}),
		g.item(conversation.Context, map[string]any{"source": "instructions"}),
		g.item(conversation.APISystem, map[string]any{"kind": "deferred_tools", "text": "The tools"}),
		g.item(conversation.APISystem, map[string]any{"kind": "date", "text": "Today's date is 2026-12-29."}),
	}
	if moved := dateAfterCompaction(alone); moved[3].ID != alone[3].ID {
		t.Errorf("nothing kept in the middle of a turn: the date moved, %v", moved)
	}
	// A prompt after the summary: the date is told with the listings.
	prompted := []conversation.Item{
		g.item(conversation.Compaction, map[string]any{"summary": "s"}),
		g.item(conversation.AssistantMessage, map[string]any{"text": "kept"}),
		g.item(conversation.UserMessage, map[string]any{"text": "next"}),
		g.item(conversation.APISystem, map[string]any{"kind": "date", "text": "Today's date is 2026-12-29."}),
	}
	if got, want := roles(HistoryToMessagesWith(prompted, mappers)), "user:summary | assistant:kept | user:next | system:Today's date is 2026-12-29."; got != want {
		t.Errorf("with a prompt:\n%s\nwant\n%s", got, want)
	}
	// After an automatic compaction it stands behind the summary with a
	// prompt too (2.1.358, live, probes kow, kok, ksw and ksk of
	// 2026-12-30), and the tokens left told with a prompt that was
	// refused as too long go when they are told again (kor, ksr).
	auto := []conversation.Item{
		g.item(conversation.Compaction, map[string]any{"summary": "s", "automatic": true}),
		g.item(conversation.AssistantMessage, map[string]any{"text": "kept"}),
		g.item(conversation.UserMessage, map[string]any{"text": "next"}),
		g.item(conversation.APISystem, map[string]any{"kind": "total_tokens_reminder", "text": "<total_tokens>15 tokens left</total_tokens>"}),
		g.item(conversation.APISystem, map[string]any{"kind": "deferred_tools", "text": "The tools"}),
		g.item(conversation.APISystem, map[string]any{"kind": "total_tokens_reminder", "text": "<total_tokens>15 tokens left</total_tokens>"}),
		g.item(conversation.APISystem, map[string]any{"kind": "date", "text": "Today's date is 2026-12-29."}),
		g.item(conversation.AssistantMessage, map[string]any{"text": "answer"}),
		g.item(conversation.UserMessage, map[string]any{"text": "later"}),
		g.item(conversation.APISystem, map[string]any{"kind": "total_tokens_reminder", "text": "<total_tokens>15 tokens left</total_tokens>"}),
	}
	moved := dateAfterCompaction(auto)
	if ids, want := []string{moved[1].ID, moved[2].ID, moved[3].ID, moved[4].ID, moved[5].ID, moved[8].ID}, []string{auto[6].ID, auto[1].ID, auto[2].ID, auto[4].ID, auto[5].ID, auto[9].ID}; len(moved) != 9 || strings.Join(ids, " ") != strings.Join(want, " ") {
		t.Errorf("after an automatic compaction: %d items %v, want %v", len(moved), ids, want)
	}
	// Right behind the summary already, and a changed date: as stored.
	for _, items := range [][]conversation.Item{
		{g.item(conversation.Compaction, map[string]any{"summary": "s"}),
			g.item(conversation.APISystem, map[string]any{"kind": "date", "text": "Today's date is 2026-12-29."}),
			g.item(conversation.AssistantMessage, map[string]any{"text": "a"})},
		{g.item(conversation.Compaction, map[string]any{"summary": "s"}),
			g.item(conversation.AssistantMessage, map[string]any{"text": "a"}),
			g.item(conversation.APISystem, map[string]any{"kind": "date", "text": "The date has changed. Today's date is now 2026-12-30."})},
	} {
		if moved := dateAfterCompaction(items); moved[1].ID != items[1].ID {
			t.Errorf("moved: %v", moved)
		}
	}
}
