package providers

import (
	"reflect"
	"testing"
)

// Claude Code 2.1.339's layout for a model without mid-conversation
// system messages (parity harness model/id, model/id-tools): each
// announcement is its own reminder before the prompt; after tool results
// the reminders join the last result's text.
func TestLegacyReminders(t *testing.T) {
	r := SystemReminder
	sys := Message{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "env"}, TextBlock{Text: "date"}}}
	msgs := []Message{
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("context")}, TextBlock{Text: "prompt"}}},
		sys,
		{Role: RoleAssistant, Blocks: []ContentBlock{ToolUseBlock{CallID: "c1", Name: "Bash"}}},
		{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"}}},
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("tokens")}}},
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "skills"}}},
	}
	got := LegacyReminders(msgs)
	want := []Message{
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("context")}, TextBlock{Text: r("env")}, TextBlock{Text: r("date")}, TextBlock{Text: "prompt"}}},
		msgs[2],
		{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out\n\n" + r("tokens") + "\n\n" + r("skills"), Notes: []string{r("tokens"), r("skills")}}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
	if msgs[0].Blocks[1].(TextBlock).Text != "prompt" || msgs[3].Blocks[0].(ToolResultBlock).Content != "out" {
		t.Fatal("input modified")
	}
	if sys.Text() != "env\n\ndate" {
		t.Fatalf("system text %q", sys.Text())
	}
}
