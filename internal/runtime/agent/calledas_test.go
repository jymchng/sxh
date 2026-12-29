package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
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
	item, err := toolCallItem(TurnRequest{SessionID: "ses_1", TurnID: "t1"}, "r1", use, providers.Message{}, true)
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

// ARCH-01, OWN-122: the daemon says whether a Bash call only reads, in
// the tool_call item (only_reads); the client counts by it and never
// reads the command itself.
func TestToolCallItemSaysWhetherBashOnlyReads(t *testing.T) {
	for _, c := range []struct {
		name, input string
		want        any
	}{
		{"Bash", `{"command":"ls /etc"}`, true},
		{"Bash", `{"command":"echo $HOME"}`, false},
		{"Bash", `{"command":"rm x"}`, false},
		{"Bash", `{}`, false},
		{"Read", `{"file_path":"/etc/hosts"}`, nil},
	} {
		it, err := toolCallItem(TurnRequest{SessionID: "s", TurnID: "t"}, "r", providers.ToolUseBlock{CallID: "c", Name: c.name, Input: json.RawMessage(c.input)}, providers.Message{}, true)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(it.Content, &got); err != nil {
			t.Fatal(err)
		}
		if got["only_reads"] != c.want {
			t.Errorf("%s %s: only_reads = %v, want %v", c.name, c.input, got["only_reads"], c.want)
		}
	}
}

type bashSchemaTool struct{}

func (bashSchemaTool) Definition() tools.Definition {
	return tools.Definition{Name: "Bash", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["command"],"properties":{"command":{"type":"string"},"description":{"type":"string"},"timeout":{"type":"number"}}}`)}
}

func (bashSchemaTool) Execute(context.Context, json.RawMessage) (tools.Result, error) {
	return tools.Result{}, nil
}

// Claude Code 2.1.358 (live, oddbash and one command a run): a Bash
// call whose input the tool refuses (a number as description, an
// unknown key) counts as one that may change, whatever its command.
func TestRefusedBashInputDoesNotCountAsOnlyReading(t *testing.T) {
	reg := tools.NewRegistry()
	if err := reg.Register(bashSchemaTool{}); err != nil {
		t.Fatal(err)
	}
	l := &Loop{executor: tools.NewExecutor(reg, nil, time.Minute, observability.NewNopLogger(), nil)}
	for input, want := range map[string]bool{
		`{"command":"echo hi"}`:                 true,
		`{"command":"echo hi","timeout":1000}`:  true,
		`{"command":"echo hi","description":5}`: false,
		`{"command":"echo hi","bogus":true}`:    false,
	} {
		use := providers.ToolUseBlock{CallID: "c", Name: "Bash", Input: json.RawMessage(input)}
		it, err := toolCallItem(TurnRequest{SessionID: "s", TurnID: "t"}, "r", use, providers.Message{}, l.inputOK(use))
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(it.Content, &got); err != nil {
			t.Fatal(err)
		}
		if got["only_reads"] != want {
			t.Errorf("%s: only_reads = %v, want %v", input, got["only_reads"], want)
		}
	}
}
