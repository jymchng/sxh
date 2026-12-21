package extmodule

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// D352-58 (Claude Code 2.1.353, live: captures
// cc-2.1.353/tool-call-markers p15): PostToolUse's tool_response for a
// Bash command moved to the background so that a message can be read is
// an empty success with the task's id and output file and both
// "backgrounded" marks; the text the model reads is not in stdout.
func TestToolResponseOfABackgroundedCommand(t *testing.T) {
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	call := &agent.ToolCallInfo{Name: "Bash", Input: json.RawMessage(`{"command":"echo early-line; sleep 40; echo end"}`)}
	moved := tools.Result{Output: "early-line\nCommand was moved to the background (ID: b1) so that a message that arrived while it was running can reach you; it was not interrupted.",
		Data: map[string]any{"process_id": "b1", "pid": 7, "backgrounded": true, "auto": true, "output_file": "/tmp/tasks/b1.output",
			"for_message": true, "backgroundedToDeliverMessage": true}}
	want := `{"backgroundOutputPath":"/tmp/tasks/b1.output","backgroundTaskId":"b1","backgroundedForAgentReport":true,"backgroundedToDeliverMessage":true,"interrupted":false,"isImage":false,"noOutputExpected":false,"stderr":"","stdout":""}`
	if got := js(toolResponse(call, &moved)); got != want {
		t.Errorf("moved for a message:\n got %s\nwant %s", got, want)
	}
	// Moved for a subagent's report (D352-57): the same empty success.
	report := tools.Result{Output: "Command was moved to the background (ID: b2) …",
		Data: map[string]any{"process_id": "b2", "backgrounded": true, "output_file": "/tmp/tasks/b2.output", "backgroundedForAgentReport": true}}
	want = `{"backgroundOutputPath":"/tmp/tasks/b2.output","backgroundTaskId":"b2","backgroundedForAgentReport":true,"interrupted":false,"isImage":false,"noOutputExpected":false,"stderr":"","stdout":""}`
	if got := js(toolResponse(call, &report)); got != want {
		t.Errorf("moved for a report:\n got %s\nwant %s", got, want)
	}
	// A command that ran to its end keeps its output and has no task.
	done := tools.Result{Output: "early-line\nend"}
	want = `{"interrupted":false,"isImage":false,"noOutputExpected":false,"stderr":"","stdout":"early-line\nend"}`
	if got := js(toolResponse(call, &done)); got != want {
		t.Errorf("finished:\n got %s\nwant %s", got, want)
	}
}
