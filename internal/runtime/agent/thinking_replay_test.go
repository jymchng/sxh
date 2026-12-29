package agent

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// Knowledge 01:113: the signed thinking of a response is stored on its
// first item (its assistant_message, else its first tool_call) and
// comes back on the rebuilt assistant message, so a session loaded
// after a daemon restart replays it.
func TestThinkingStoredAndRebuilt(t *testing.T) {
	tr := TurnRequest{SessionID: "s", TurnID: "t"}
	think := func(sig string) *providers.ThinkingReplay {
		return &providers.ThinkingReplay{Model: "claude-x", Blocks: []json.RawMessage{
			json.RawMessage(`{"type":"thinking","thinking":"hm","signature":"` + sig + `"}`)}}
	}
	use := func(id string) providers.ToolUseBlock {
		return providers.ToolUseBlock{CallID: id, Name: "Read", Input: json.RawMessage(`{}`)}
	}
	// Response 1: text and a call; its thinking goes on the text item.
	r1 := providers.Message{Role: providers.RoleAssistant, Thinking: think("S1")}
	text, err := assistantItem(tr, "looking", r1)
	if err != nil {
		t.Fatal(err)
	}
	noThink := r1
	noThink.Thinking = nil
	call1, _ := toolCallItem(tr, text.ID, use("c1"), noThink, true)
	res1, _ := conversation.New("s", "t", conversation.ToolResult, json.RawMessage(`{"call_id":"c1","output":"ok"}`))
	// Response 2: calls only; its thinking goes on the first call.
	r2 := providers.Message{Role: providers.RoleAssistant, Thinking: think("S2")}
	call2, _ := toolCallItem(tr, "resp2", use("c2"), r2, true)
	call3, _ := toolCallItem(tr, "resp2", use("c3"), noThink, true)
	res2, _ := conversation.New("s", "t", conversation.ToolResult, json.RawMessage(`{"call_id":"c2","output":"ok"}`))
	res3, _ := conversation.New("s", "t", conversation.ToolResult, json.RawMessage(`{"call_id":"c3","output":"ok"}`))
	// Response 3: text without thinking.
	plain, _ := assistantItem(tr, "done", providers.Message{})

	var stored struct {
		Thinking *providers.ThinkingReplay `json:"thinking_replay"`
	}
	if err := json.Unmarshal(text.Content, &stored); err != nil || stored.Thinking == nil || stored.Thinking.Model != "claude-x" {
		t.Fatalf("assistant item content %s", text.Content)
	}
	for _, it := range []*conversation.Item{call1, call3, plain} {
		stored.Thinking = nil
		_ = json.Unmarshal(it.Content, &stored)
		if stored.Thinking != nil {
			t.Fatalf("item %s stores thinking that is not its own", it.Content)
		}
	}

	msgs := HistoryToMessages([]conversation.Item{*text, *call1, *res1, *call2, *call3, *res2, *res3, *plain})
	var got []*providers.ThinkingReplay
	for _, m := range msgs {
		if m.Role == providers.RoleAssistant {
			got = append(got, m.Thinking)
		}
	}
	sig := func(th *providers.ThinkingReplay) string {
		if th == nil || len(th.Blocks) != 1 {
			return ""
		}
		var b struct {
			Signature string `json:"signature"`
		}
		_ = json.Unmarshal(th.Blocks[0], &b)
		return th.Model + "/" + b.Signature
	}
	if len(got) != 3 || sig(got[0]) != "claude-x/S1" || sig(got[1]) != "claude-x/S2" || got[2] != nil {
		t.Fatalf("rebuilt thinking = %q %q %v (of %d)", sig(got[0]), sig(got[1]), got, len(got))
	}
}
