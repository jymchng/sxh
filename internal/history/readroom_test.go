package history

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// TOOL-116: the context when a response's calls run, as Claude Code
// 2.1.358 measures it for the room of allow_large (live, probes q00,
// q02, q05, t1, u1 to u3 and s8 of 2026-12-29; the room in each banner
// is 70% of 367000 less this figure).
func TestContextAtCalls(t *testing.T) {
	user := func(text string) providers.Message {
		return providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}
	}
	call := func(id string) providers.Message {
		return providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{CallID: id, Name: "Read", Input: []byte(`{}`)}}}
	}
	result := func(id, text string) providers.Message {
		return providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: id, Content: text}}}
	}
	var many strings.Builder
	for i := 1; i <= 30000; i++ {
		fmt.Fprintf(&many, "%d\t%d\n", i, i)
	}
	many.WriteString("30001\t")
	model := "claude-opus-5-6"
	req := func(msgs ...providers.Message) *providers.Request {
		return &providers.Request{Model: model, Messages: msgs}
	}
	anchors := func(prevTotal int64, prevMsgs int, lastTotal int64) anchorPair {
		return anchorPair{prev: responseAnchor{total: prevTotal, messages: prevMsgs}, hasPrev: true,
			last: responseAnchor{total: lastTotal}, hasLast: true}
	}
	// A short result after a response of 100 + 10 tokens: 117 (q00).
	if got := contextAtCalls(anchors(110, 1, 110), req(user("go"), call("a"), result("a", "588895 p600.txt"))); got != 117 {
		t.Errorf("short result: %d, want 117", got)
	}
	// A read of 30000 numbered lines: 110 + 168870 (q02).
	if got := contextAtCalls(anchors(110, 1, 110), req(user("go"), call("a"), result("a", many.String()))); got != 168980 {
		t.Errorf("large result: %d, want 168980", got)
	}
	// The usage of the response that makes the calls, when larger (u2, u3).
	if got := contextAtCalls(anchors(110, 1, 50010), req(user("go"), call("a"), result("a", "hi"))); got != 50010 {
		t.Errorf("larger usage of the calling response: %d, want 50010", got)
	}
	// The first response: its own usage (t1).
	first := anchorPair{last: responseAnchor{total: 50010}, hasLast: true}
	if got := contextAtCalls(first, req(user("go"))); got != 50010 {
		t.Errorf("first response: %d, want 50010", got)
	}
	// A banner counts in its reminder tags: 18 tokens more (q05).
	banner := providers.Message{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "[Truncated: PARTIAL view]"}}}
	with := contextAtCalls(anchors(110, 1, 110), req(user("go"), call("a"), result("a", "hi"), banner))
	plain := contextAtCalls(anchors(110, 1, 110), req(user("go"), call("a"), result("a", "hi"), user("[Truncated: PARTIAL view]")))
	if with-plain != 18 {
		t.Errorf("banner: %d more than its text, want 18", with-plain)
	}
	// The second call of a response counts, the first does not (s8).
	two := providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
		providers.ToolUseBlock{CallID: "a", Name: "Read", Input: []byte(`{"file_path":"/tmp/a.txt"}`)},
		providers.ToolUseBlock{CallID: "b", Name: "Read", Input: []byte(`{"file_path":"/tmp/b.txt"}`)}}}
	one := contextAtCalls(anchors(110, 1, 110), req(user("go"), call("a"), result("a", "hi")))
	both := contextAtCalls(anchors(110, 1, 110), req(user("go"), two, result("a", "hi")))
	if want := one + EstimateText("Read") + EstimateText(`{"file_path":"/tmp/b.txt"}`); both != want {
		t.Errorf("second call: %d, want %d", both, want)
	}
	// A conversation rewritten since (fewer messages than the anchor
	// saw): everything is estimated.
	if got := contextAtCalls(anchors(900000, 9, 0), req(user("hi"))); got != EstimateText("hi") {
		t.Errorf("rewritten conversation: %d", got)
	}
}
