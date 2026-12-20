package history

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// get_context_usage's messageBreakdown as Claude Code 2.1.351 (parity
// scenario sdk/context; captures cc-2.1.351/sdkctl sdk2-ctx and
// sdk3-ctx): tool calls and results by tool, the notices as attachments
// under Claude Code's type names, with the transcript's session_context
// and prompt_snapshot records, largest first.
func TestMessageBreakdown(t *testing.T) {
	notice := func(kind, text string) conversation.Item {
		c, _ := json.Marshal(map[string]string{"kind": kind, "text": text})
		return conversation.Item{Type: conversation.APISystem, Content: c}
	}
	p := &agent.Preview{
		System: strings.Repeat("system prompt text ", 200),
		Messages: []providers.Message{
			{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "a notice"}}},
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "please read the file"}}},
			{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
				providers.TextBlock{Text: "Reading."},
				providers.ToolUseBlock{CallID: "c1", Name: "Read", Input: json.RawMessage(`{"file_path":"a.txt"}`)},
			}},
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c1", Content: strings.Repeat("line\n", 50)}}},
		},
		Items: []conversation.Item{
			notice("environment", strings.Repeat("env ", 40)),
			notice(noticeKindSkills, strings.Repeat("- skill: text\n", 30)),
			notice("deferred_tools", "CronCreate\nCronDelete"),
			notice("date", "Today's date is 2026-12-20."),
			notice("", "bare reminder"),
		},
	}
	mb := messageBreakdown(p, true)
	var names []string
	var sum int64
	for i, a := range mb.AttachmentsByType {
		names = append(names, a.Name)
		sum += a.Tokens
		if i > 0 && a.Tokens > mb.AttachmentsByType[i-1].Tokens {
			t.Fatalf("attachments are not largest first: %+v", mb.AttachmentsByType)
		}
	}
	got := strings.Join(names, ",")
	if !strings.HasPrefix(got, "prompt_snapshot,skill_listing,environment,") {
		t.Fatalf("attachments = %s", got)
	}
	for _, want := range []string{"deferred_tools_delta", "date", "session_context", "system_reminder"} {
		if !strings.Contains(","+got+",", ","+want+",") {
			t.Fatalf("attachments = %s, want %s among them", got, want)
		}
	}
	if sum != mb.AttachmentTokens || mb.AttachmentTokens <= EstimateText(p.System) {
		t.Fatalf("attachment tokens %d, by type %d", mb.AttachmentTokens, sum)
	}
	if len(mb.ToolCallsByType) != 1 || mb.ToolCallsByType[0].Name != "Read" ||
		mb.ToolCallsByType[0].CallTokens != mb.ToolCallTokens || mb.ToolCallsByType[0].ResultTokens != mb.ToolResultTokens ||
		mb.ToolCallTokens <= 0 || mb.ToolResultTokens <= mb.ToolCallTokens {
		t.Fatalf("tool calls = %+v (%d, %d)", mb.ToolCallsByType, mb.ToolCallTokens, mb.ToolResultTokens)
	}
	if mb.UserMessageTokens <= 0 || mb.AssistantMessageTokens <= 0 {
		t.Fatalf("messages = %+v", mb)
	}

	// Without the system prompt snapshot (bare mode, or switched off)
	// there is no such record; a conversation that has not begun has
	// none at all.
	off := messageBreakdown(p, false)
	for _, a := range off.AttachmentsByType {
		if a.Name == attachmentPromptSnapshot {
			t.Fatalf("prompt_snapshot without the snapshot: %+v", off.AttachmentsByType)
		}
	}
	if off.AttachmentTokens != mb.AttachmentTokens-EstimateText(p.System) {
		t.Fatalf("attachment tokens without the snapshot = %d", off.AttachmentTokens)
	}
	empty := messageBreakdown(&agent.Preview{System: p.System}, true)
	if len(empty.AttachmentsByType) != 0 || empty.AttachmentTokens != 0 || empty.ToolCallsByType == nil {
		t.Fatalf("an empty conversation = %+v", empty)
	}
}

// slashCommands counts the listed skills and their listing's tokens.
func TestSlashCommandsUsage(t *testing.T) {
	got := slashCommandsUsage([]ContextSkill{{Name: "a", Tokens: 40}, {Name: "b", Tokens: 2}})
	if got.TotalCommands != 2 || got.IncludedCommands != 2 || got.Tokens != 42 {
		t.Fatalf("slash commands = %+v", got)
	}
}
