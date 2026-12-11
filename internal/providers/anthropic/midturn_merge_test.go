package anthropic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Input taken at a tool round (a command sent now, COMP-41) goes in the
// user message of the tool results, as Claude Code 2.1.341 sends it
// (captures/cc-2.1.341/sendnow-commands/a4-custom-shell); a user message
// after an assistant message stays its own.
func TestToolRoundInputJoinsToolResults(t *testing.T) {
	req := providers.Request{
		System: "be helpful",
		Messages: []providers.Message{
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}},
			{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{CallID: "toolu_1", Name: "Bash", Input: json.RawMessage(`{}`)}}},
			{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "toolu_1", Content: "moved"}}},
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
				providers.TextBlock{Text: "<command-message>hello</command-message>\n"},
				providers.TextBlock{Text: "Say hello.\n"},
			}},
		},
		Tools: []providers.ToolDef{{Name: "Bash", InputSchema: []byte(`{"type":"object"}`)}},
	}
	got := capture(t, req)
	want := []string{
		"msg 0 user",
		"msg 1 assistant tool_use Bash",
		"msg 2 user tool_result",
		"msg 2 user text \"<command-message>hello</co\"",
		"msg 2 user text \"Say hello.\"",
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in:\n%s", w, got)
		}
	}
	if strings.Contains(got, "msg 3") {
		t.Fatalf("the command went in a message of its own:\n%s", got)
	}
}
