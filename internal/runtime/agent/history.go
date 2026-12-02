package agent

import (
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
)

// HistoryToMessages maps durable conversation items onto provider messages
// with the built-in mappings only. See HistoryToMessagesWith.
func HistoryToMessages(items []conversation.Item) []providers.Message {
	return HistoryToMessagesWith(items, nil)
}

// HistoryToMessagesWith rebuilds the provider message sequence the loop
// produced live:
//
//   - user_message -> one user text message;
//   - assistant_message plus the tool_call items of the same model
//     response -> ONE assistant message (text first, then tool uses);
//     tool_call items are tied to their response by "response_id" (the
//     assistant item id), falling back to adjacency for older rows;
//   - consecutive tool_result items -> ONE tool message;
//   - system and reasoning items are skipped;
//   - any other type goes through mappers (a mapper also overrides a
//     built-in type); unmapped unknown types are skipped.
func HistoryToMessagesWith(items []conversation.Item, mappers map[conversation.ItemType]ItemMapper) []providers.Message {
	out := make([]providers.Message, 0, len(items))
	// openResp is the response id of the trailing assistant message when
	// tool calls may still be appended to it ("" = adjacency only).
	openAssistant := false
	openResp := ""
	closeAssistant := func() { openAssistant, openResp = false, "" }

	for _, it := range items {
		if m, ok := mappers[it.Type]; ok && m != nil {
			msgs, keep := m(it)
			if keep {
				out = append(out, msgs...)
				closeAssistant()
			}
			continue
		}
		var content struct {
			Text       string          `json:"text"`
			CallID     string          `json:"call_id"`
			Name       string          `json:"name"`
			Arguments  json.RawMessage `json:"arguments"`
			Output     json.RawMessage `json:"output"`
			IsError    bool            `json:"is_error"`
			ResponseID string          `json:"response_id"`
		}
		switch it.Type {
		case conversation.UserMessage, conversation.AssistantMessage, conversation.ToolCall, conversation.ToolResult,
			conversation.Context:
			if err := it.Decode(&content); err != nil {
				continue
			}
		default:
			continue // system, reasoning, unmapped extension types
		}
		switch it.Type {
		case conversation.Context:
			// Extra turn context joins the preceding user message (no
			// back-to-back user messages); otherwise it stands alone.
			if content.Text == "" {
				continue
			}
			if last := len(out) - 1; last >= 0 && out[last].Role == providers.RoleUser {
				out[last].Blocks = append(out[last].Blocks, providers.TextBlock{Text: content.Text})
			} else {
				out = append(out, providers.Message{Role: providers.RoleUser,
					Blocks: []providers.ContentBlock{providers.TextBlock{Text: content.Text}}})
			}
			closeAssistant()
		case conversation.UserMessage:
			out = append(out, providers.Message{Role: providers.RoleUser,
				Blocks: []providers.ContentBlock{providers.TextBlock{Text: content.Text}}})
			closeAssistant()
		case conversation.AssistantMessage:
			out = append(out, providers.Message{Role: providers.RoleAssistant,
				Blocks: []providers.ContentBlock{providers.TextBlock{Text: content.Text}}})
			openAssistant, openResp = true, it.ID
		case conversation.ToolCall:
			use := providers.ToolUseBlock{CallID: content.CallID, Name: content.Name, Input: content.Arguments}
			last := len(out) - 1
			sameResponse := openAssistant && last >= 0 && out[last].Role == providers.RoleAssistant &&
				(content.ResponseID == "" || openResp == "" || content.ResponseID == openResp)
			if sameResponse {
				out[last].Blocks = append(out[last].Blocks, use)
				if openResp == "" {
					openResp = content.ResponseID
				}
			} else {
				out = append(out, providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{use}})
				openAssistant, openResp = true, content.ResponseID
			}
		case conversation.ToolResult:
			block := providers.ToolResultBlock{CallID: content.CallID, Content: resultText(content.Output), IsError: content.IsError}
			if last := len(out) - 1; last >= 0 && out[last].Role == providers.RoleTool {
				out[last].Blocks = append(out[last].Blocks, block)
			} else {
				out = append(out, providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{block}})
			}
			closeAssistant()
		}
	}
	return out
}

// resultText recovers the model-visible tool output from a stored
// tool_result "output" field: the loop stores {"output": text,
// "is_error": bool}; other writers may store a JSON string or any JSON.
func resultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var wrapped struct {
		Output *string `json:"output"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.Output != nil {
		return *wrapped.Output
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// ToolDefs maps the registry onto provider tool definitions.
func ToolDefs(reg *tools.Registry) []providers.ToolDef {
	if reg == nil {
		return nil
	}
	return toProviderDefs(reg.List())
}

func toProviderDefs(defs []tools.Definition) []providers.ToolDef {
	out := make([]providers.ToolDef, 0, len(defs))
	for _, d := range defs {
		out = append(out, providers.ToolDef{
			Name: d.Name, Description: d.Description, InputSchema: d.InputSchema,
		})
	}
	return out
}
