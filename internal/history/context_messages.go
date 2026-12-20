package history

import (
	"encoding/json"
	"sort"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// The Messages split and the slash-command listing of Claude Code
// 2.1.351's get_context_usage (messageBreakdown, slashCommands; captures
// cc-2.1.351/sdkctl sdk2-ctx, parity scenario sdk/context). Claude Code
// splits its conversation into tool calls, tool results, attachments
// (by type), assistant and user messages; sxh's notices (api_system
// items) are its attachments, named as Claude Code names them.

// MessageBreakdown is the conversation split by kind (estimates).
type MessageBreakdown struct {
	ToolCallTokens          int64            `json:"tool_call_tokens"`
	ToolResultTokens        int64            `json:"tool_result_tokens"`
	AttachmentTokens        int64            `json:"attachment_tokens"`
	AssistantMessageTokens  int64            `json:"assistant_message_tokens"`
	UserMessageTokens       int64            `json:"user_message_tokens"`
	RedirectedContextTokens int64            `json:"redirected_context_tokens"`
	UnattributedTokens      int64            `json:"unattributed_tokens"`
	ToolCallsByType         []ToolCallTokens `json:"tool_calls_by_type"`
	AttachmentsByType       []NamedTokens    `json:"attachments_by_type"`
}

// ToolCallTokens are one tool's calls and results.
type ToolCallTokens struct {
	Name         string `json:"name"`
	CallTokens   int64  `json:"call_tokens"`
	ResultTokens int64  `json:"result_tokens"`
}

// NamedTokens is one attachment type's tokens.
type NamedTokens struct {
	Name   string `json:"name"`
	Tokens int64  `json:"tokens"`
}

// SlashCommandsUsage is the listing of the commands the model can run
// (the skills listing): how many there are, how many are listed and
// what the listing costs.
type SlashCommandsUsage struct {
	TotalCommands    int   `json:"total_commands"`
	IncludedCommands int   `json:"included_commands"`
	Tokens           int64 `json:"tokens"`
}

// attachmentNames are sxh's notice kinds by Claude Code's attachment
// type names (as internal/application's prompt.attachment names them,
// except the session's first date, which Claude Code calls "date").
var attachmentNames = map[string]string{
	noticeKindSkills:          "skill_listing",
	noticeKindAgentTypes:      "agent_listing_delta",
	"deferred_tools":          "deferred_tools_delta",
	noticeKindMCPInstructions: "mcp_instructions_delta",
	"nested_memory":           "nested_memory",
	"changed_files":           "edited_text_file",
	"task_reminder":           "todo_reminder",
	"hook_session_start":      "hook_additional_context",
	"hook_subagent_start":     "hook_additional_context",
}

// The records Claude Code 2.1.351 keeps in its transcript next to the
// notices count as attachments too (live, sdk/context: its transcript
// holds an attachment row per notice, then `session_context {context:
// {}}` and `prompt_snapshot {systemPrompt: [...]}`, and attachmentsByType
// lists them all, the snapshot first by far).
const (
	attachmentPromptSnapshot = "prompt_snapshot"
	attachmentSessionContext = "session_context"
	// sessionContextRecord is the record of a session without recorded
	// context, which is every sxh session: what Claude Code keeps there
	// is in sxh's environment notice.
	sessionContextRecord = `{"type":"session_context","context":{}}`
)

// messageBreakdown splits the conversation of a request preview.
// snapshot: the session records its system prompt (the prompt_snapshot
// attachment of its transcript, internal/homestore).
func messageBreakdown(p *agent.Preview, snapshot bool) MessageBreakdown {
	out := MessageBreakdown{ToolCallsByType: []ToolCallTokens{}, AttachmentsByType: []NamedTokens{}}
	byTool := map[string]*ToolCallTokens{}
	callName := map[string]string{}
	tool := func(name string) *ToolCallTokens {
		t := byTool[name]
		if t == nil {
			t = &ToolCallTokens{Name: name}
			byTool[name] = t
		}
		return t
	}
	for _, m := range p.Messages {
		if m.Role == providers.RoleSystem {
			continue // the notices: attachments, below
		}
		for _, b := range m.Blocks {
			n := EstimateMessage(providers.Message{Blocks: []providers.ContentBlock{b}}) - perMessageOverhead
			switch v := b.(type) {
			case providers.ToolUseBlock:
				callName[v.CallID] = v.Name
				out.ToolCallTokens += n
				tool(v.Name).CallTokens += n
			case providers.ToolResultBlock:
				out.ToolResultTokens += n
				if name := callName[v.CallID]; name != "" {
					tool(name).ResultTokens += n
				}
			default:
				if m.Role == providers.RoleAssistant {
					out.AssistantMessageTokens += n
				} else {
					out.UserMessageTokens += n
				}
			}
		}
	}
	byType := map[string]int64{}
	for _, it := range p.Items {
		if it.Type != conversation.APISystem {
			continue
		}
		var c struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if json.Unmarshal(it.Content, &c) != nil || c.Text == "" {
			continue
		}
		name := attachmentNames[c.Kind]
		if name == "" {
			name = c.Kind
		}
		if name == "" {
			name = "system_reminder"
		}
		n := EstimateText(c.Text)
		byType[name] += n
		out.AttachmentTokens += n
	}
	if len(p.Items) > 0 {
		// The records of a conversation that began.
		byType[attachmentSessionContext] += EstimateText(sessionContextRecord)
		out.AttachmentTokens += EstimateText(sessionContextRecord)
		if snapshot && p.System != "" {
			n := EstimateText(p.System)
			byType[attachmentPromptSnapshot] += n
			out.AttachmentTokens += n
		}
	}
	for name, n := range byType {
		out.AttachmentsByType = append(out.AttachmentsByType, NamedTokens{Name: name, Tokens: n})
	}
	// Largest first, as Claude Code lists them.
	sort.Slice(out.AttachmentsByType, func(i, j int) bool {
		a, b := out.AttachmentsByType[i], out.AttachmentsByType[j]
		if a.Tokens != b.Tokens {
			return a.Tokens > b.Tokens
		}
		return a.Name < b.Name
	})
	for _, t := range byTool {
		out.ToolCallsByType = append(out.ToolCallsByType, *t)
	}
	sort.Slice(out.ToolCallsByType, func(i, j int) bool {
		a, b := out.ToolCallsByType[i], out.ToolCallsByType[j]
		if x, y := a.CallTokens+a.ResultTokens, b.CallTokens+b.ResultTokens; x != y {
			return x > y
		}
		return a.Name < b.Name
	})
	return out
}

// slashCommandsUsage is the listing of the skills the model can run:
// every listed skill, and the listing's estimate.
func slashCommandsUsage(skills []ContextSkill) SlashCommandsUsage {
	out := SlashCommandsUsage{TotalCommands: len(skills), IncludedCommands: len(skills)}
	for _, s := range skills {
		out.Tokens += s.Tokens
	}
	return out
}
