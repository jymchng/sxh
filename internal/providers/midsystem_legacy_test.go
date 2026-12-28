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
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("env")}, TextBlock{Text: r("date")}, TextBlock{Text: r("context") + "\n"}, TextBlock{Text: "prompt"}}},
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

// Claude Code 2.1.354 (live, zhk, zhl): the notices, the user context,
// the date, then the prompt; a newline ends the block before the prompt.
func TestLegacyRemindersDateLast(t *testing.T) {
	r := SystemReminder
	date := "Today's date is 2026-12-22."
	got := LegacyReminders([]Message{
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("context") + "\n"}, TextBlock{Text: "prompt"}}},
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "env"}, TextBlock{Text: date}}},
	})
	want := []Message{{Role: RoleUser, Blocks: []ContentBlock{
		TextBlock{Text: r("env")}, TextBlock{Text: r("context")}, TextBlock{Text: r(date) + "\n"}, TextBlock{Text: "prompt"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

// What follows tool results goes in a system message without its tags to
// a model that takes one; a message of the user stays the user's (live
// 2.1.354, yhook, yfiles).
func TestHoistReminders(t *testing.T) {
	r := SystemReminder
	result := Message{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"}}}
	call := Message{Role: RoleAssistant, Blocks: []ContentBlock{ToolUseBlock{CallID: "c1", Name: "Bash"}}}
	got := hoistReminders([]Message{call, result, {Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("hook said")}}},
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "skills"}}}})
	want := []Message{call, result, {Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "hook said"}, TextBlock{Text: "skills"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
	// Read's nested instruction files stay a reminder of the user's side.
	nested := []Message{call, result, {Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("Contents of /ws/sub/CLAUDE.md:\n\nrule\n")}}}}
	if got := hoistReminders(nested); !reflect.DeepEqual(got, nested) {
		t.Fatalf("a nested instruction file moved: %#v", got)
	}
	// The ask for a visible answer after an empty reply stays a text
	// block behind the results (Claude Code 2.1.358, live:
	// auto-empty-main after-tool).
	asked := []Message{call, {Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"},
		TextBlock{Text: r("[Your previous response had no visible output. Please continue and produce a user-visible response.]")}}}}
	if got := hoistReminders(asked); !reflect.DeepEqual(got, asked) {
		t.Fatalf("the ask for a visible answer moved: %#v", got)
	}
	said := []Message{call, result, {Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: "the user's words"}}}}
	if got := hoistReminders(said); !reflect.DeepEqual(got, said) {
		t.Fatalf("a user's message moved: %#v", got)
	}
}

// The instruction files a tool reached stand behind its result, one
// reminder each (live 2.1.354, zinst).
func TestSinkNested(t *testing.T) {
	r := SystemReminder
	result := Message{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"}}}
	msgs := []Message{result, {Role: RoleSystem, Blocks: []ContentBlock{
		TextBlock{Text: "Contents of /a/CLAUDE.md:\n\nA\n\n\nContents of /b/CLAUDE.md:\n\nB\n"}, TextBlock{Text: "skills"}}}}
	got := sinkNested(msgs)
	want := []Message{
		{Role: RoleTool, Blocks: []ContentBlock{result.Blocks[0], TextBlock{Text: r("Contents of /a/CLAUDE.md:\n\nA\n")}, TextBlock{Text: r("Contents of /b/CLAUDE.md:\n\nB\n")}}},
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "skills"}}},
	}
	if !reflect.DeepEqual(got, want) || len(msgs[0].Blocks) != 1 {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}
