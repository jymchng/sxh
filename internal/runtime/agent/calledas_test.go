package agent

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// OWN-122: a call the model made by an older name of a tool (KillShell
// for TaskStop) runs and is recorded as the tool, and goes back to the
// model as it was made (Claude Code 2.1.358, live, parity run oddtools
// step 40: the history names KillShell).
func TestCallByAnOlderNameGoesBackAsCalled(t *testing.T) {
	use := providers.ToolUseBlock{CallID: "c1", Name: "TaskStop", Input: json.RawMessage(`{"task_id":"b1"}`),
		CalledAs: "KillShell", CalledInput: json.RawMessage(`{"shell_id":"b1"}`)}
	msg := assistantMessage("", []providers.ToolUseBlock{use, {CallID: "c2", Name: "Read", Input: json.RawMessage(`{}`)}})
	got := msg.ToolUses()
	if len(got) != 2 || got[0].Name != "KillShell" || string(got[0].Input) != `{"shell_id":"b1"}` || got[1].Name != "Read" {
		t.Fatalf("in the turn: %+v", got)
	}
	// The stored item keeps both, and the history built from it names
	// the call as made.
	item, err := toolCallItem(TurnRequest{SessionID: "ses_1", TurnID: "t1"}, "r1", use, providers.Message{})
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Name     string `json:"name"`
		CalledAs string `json:"called_as"`
	}
	if item.Decode(&c) != nil || c.Name != "TaskStop" || c.CalledAs != "KillShell" {
		t.Fatalf("item: %+v", c)
	}
	result, err := conversation.New("ses_1", "t1", conversation.ToolResult, mustJSON(map[string]any{"call_id": "c1", "output": "stopped"}))
	if err != nil {
		t.Fatal(err)
	}
	msgs := HistoryToMessages([]conversation.Item{*item, *result})
	var seen []string
	for _, m := range msgs {
		for _, u := range m.ToolUses() {
			seen = append(seen, u.Name+" "+string(u.Input))
		}
	}
	if len(seen) != 1 || seen[0] != `KillShell {"shell_id":"b1"}` {
		t.Fatalf("history: %v", seen)
	}
}

// OWN-122: an empty system prompt given in place of the default one
// (--system-prompt "") leaves the identity line alone (Claude Code
// 2.1.358, live, parity run oddcli/sysprompt-empty).
func TestEmptyReplacementPromptIsTheIdentityAlone(t *testing.T) {
	if !replacesPrompt(ModelSettings{SystemReplace: true}) || replacesPrompt(ModelSettings{System: "x"}) {
		t.Fatal("replacesPrompt")
	}
	system, _, blocks := systemPrompt(promptSpec{identity: "You are a Claude agent.", replace: true}, nil)
	if system != "You are a Claude agent." || len(blocks) != 1 {
		t.Fatalf("system %q, %d blocks", system, len(blocks))
	}
}
