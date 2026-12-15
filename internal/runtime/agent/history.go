package agent

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/toolnames"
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
//   - user_message -> one user text message (a queued prompt delivered
//     mid-turn, "delivered": "mid_turn", is wrapped by MidTurnText; a
//     task notification taken mid-turn, which carries a "source" other
//     than user, is not; a background task's <task-notification> from
//     the daemon goes in Claude Code's system notification frame,
//     TaskNotificationText; a command the user ran, "slash_command": {name,
//     args}, goes as Claude Code's command tags, CommandText, and the
//     context item after it adds the command's prompt as a second text
//     block);
//   - assistant_message plus the tool_call items of the same model
//     response -> ONE assistant message (text first, then tool uses);
//     tool_call items are tied to their response by "response_id" (the
//     assistant item id), falling back to adjacency for older rows;
//   - consecutive tool_result items -> ONE tool message; a stored error
//     result without text that holds an exit code (a command) gets its
//     text from the stored exit_code, timed_out and timeout_ms, "Exit
//     code 143" (tools.FailedCommandText); the adapters give the others
//     a text (providers.ToolResultBlock.ModelText);
//   - api_system items -> a system message (consecutive ones fold into
//     one, their texts a blank line apart: Claude Code's mid-conversation
//     system message);
//   - the signed thinking blocks the first item of a response stores
//     ("thinking_replay") go back on its assistant message
//     (providers.Message.Thinking), for the provider to replay;
//   - system and reasoning items are skipped;
//   - any other type goes through mappers (a mapper also overrides a
//     built-in type); unmapped unknown types are skipped;
//   - a tool call still without a result when the conversation moves on
//     (a user message, context, a new model response or mapped messages)
//     gets an error result saying it was not executed. Providers reject a
//     tool use without a result, which would fail every later turn; a
//     turn cancelled at an approval or a daemon crash mid-tool can leave
//     one. Calls at the very end of the history are left alone (their
//     turn may still be running).
func HistoryToMessagesWith(items []conversation.Item, mappers map[conversation.ItemType]ItemMapper) []providers.Message {
	out := make([]providers.Message, 0, len(items))
	// openResp is the response id of the trailing assistant message when
	// tool calls may still be appended to it ("" = adjacency only).
	openAssistant := false
	openResp := ""
	closeAssistant := func() { openAssistant, openResp = false, "" }
	// pending holds the calls of the open model response without a result
	// yet, in call order; synthesized marks calls given a filler result.
	var pending []string
	synthesized := map[string]bool{}
	flush := func() {
		if len(pending) == 0 {
			return
		}
		blocks := make([]providers.ContentBlock, 0, len(pending))
		for _, id := range pending {
			blocks = append(blocks, providers.ToolResultBlock{CallID: id, Content: MissingResultText, IsError: true})
			synthesized[id] = true
		}
		pending = nil
		if last := len(out) - 1; last >= 0 && out[last].Role == providers.RoleTool {
			out[last].Blocks = append(out[last].Blocks, blocks...)
		} else {
			out = append(out, providers.Message{Role: providers.RoleTool, Blocks: blocks})
		}
	}

	for _, it := range items {
		if IsInnerItem(it) {
			// A REPL script's inner call: the model reads the REPL
			// call's result, not its calls (Code Mode).
			continue
		}
		if m, ok := mappers[it.Type]; ok && m != nil {
			msgs, keep := m(it)
			if keep {
				if len(msgs) > 0 {
					flush()
				}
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
			ExitCode   *int            `json:"exit_code"`
			TimedOut   bool            `json:"timed_out"`
			TimeoutMs  int64           `json:"timeout_ms"`
			ResponseID string          `json:"response_id"`
			// ThinkingReplay: the response's signed thinking blocks,
			// on its first item (agent.thinkingContent).
			ThinkingReplay *providers.ThinkingReplay `json:"thinking_replay"`
			Delivered      string                    `json:"delivered"`
			Source         string                    `json:"source"`
			Parts          []tools.Part              `json:"parts"`
			Command        *CommandRef               `json:"slash_command"`
			// Blocks: an input of several text blocks (turn.MetaInputBlocks).
			Blocks []string `json:"blocks"`
			// Attachments: what the prompt's "@" mentions name, read at
			// the turn's start; each is a text block before the prompt.
			Attachments []string `json:"attachments"`
			// MentionImages: the images "@" mentions name (before the
			// prompt); MentionNotes: the system notes after it.
			MentionImages []struct {
				MediaType string `json:"media_type"`
				Data      string `json:"data"`
				At        int    `json:"at"` // reminder blocks before it
			} `json:"mention_images"`
			MentionNotes []string `json:"mention_notes"`
			// Images: the images sent with a prompt (turn.MetaInputImages).
			Images []struct {
				MediaType string `json:"media_type"`
				Data      string `json:"data"`
			} `json:"images"`
		}
		switch it.Type {
		case conversation.UserMessage, conversation.AssistantMessage, conversation.ToolCall, conversation.ToolResult,
			conversation.Context, conversation.APISystem:
			if err := it.Decode(&content); err != nil {
				continue
			}
		default:
			continue // system, reasoning, unmapped extension types
		}
		switch it.Type {
		case conversation.APISystem:
			if strings.TrimSpace(content.Text) == "" {
				continue
			}
			flush()
			out = appendSystemText(out, content.Text)
			closeAssistant()
		case conversation.Context:
			// Extra turn context joins the preceding user message (no
			// back-to-back user messages); otherwise it stands alone.
			if content.Text == "" {
				continue
			}
			flush()
			if last := len(out) - 1; last >= 0 && (out[last].Role == providers.RoleUser ||
				(content.Source == ContextSourceInterrupt || content.Source == ContextSourceFollowup || content.Source == ContextSourceOutputLimit) && out[last].Role == providers.RoleTool) {
				if content.Source == ContextSourceCommand {
					// Claude Code joins the command message and its prompt
					// message with a newline after the tags.
					if n := len(out[last].Blocks) - 1; n >= 0 {
						if tb, ok := out[last].Blocks[n].(providers.TextBlock); ok && !strings.HasSuffix(tb.Text, "\n") {
							tb.Text += "\n"
							out[last].Blocks[n] = tb
						}
					}
				}
				out[last].Blocks = append(out[last].Blocks, providers.TextBlock{Text: content.Text})
			} else {
				out = append(out, providers.Message{Role: providers.RoleUser,
					Blocks: []providers.ContentBlock{providers.TextBlock{Text: content.Text}}})
			}
			closeAssistant()
		case conversation.UserMessage:
			flush()
			images := func() {
				// The images of the prompt follow its text, in the same
				// user message.
				for _, im := range content.Images {
					if last := len(out) - 1; last >= 0 && im.Data != "" {
						out[last].Blocks = append(out[last].Blocks, providers.ImageBlock{MediaType: im.MediaType, Data: im.Data})
					}
				}
			}
			// What the prompt's "@" mentions name comes before its text:
			// the reminders, then the mentioned images; the notes follow
			// it in a system message (folded prompts: reminders in the
			// same user message).
			// pre: the reminders with the mentioned images among them
			// (mention order).
			var pre []providers.ContentBlock
			if content.Command == nil {
				img := 0
				for i := 0; i <= len(content.Attachments); i++ {
					for ; img < len(content.MentionImages) && content.MentionImages[img].At <= i; img++ {
						if im := content.MentionImages[img]; im.Data != "" {
							pre = append(pre, providers.ImageBlock{MediaType: im.MediaType, Data: im.Data})
						}
					}
					if i < len(content.Attachments) {
						pre = append(pre, providers.TextBlock{Text: content.Attachments[i]})
					}
				}
			}
			folded := func() []providers.ContentBlock {
				out := append([]providers.ContentBlock(nil), pre...)
				if content.Command == nil {
					for _, n := range content.MentionNotes {
						out = append(out, providers.TextBlock{Text: "<system-reminder>\n" + n + "\n</system-reminder>"})
					}
				}
				return out
			}
			notes := false
			if content.Command != nil && content.Command.Name != "" {
				out = append(out, providers.Message{Role: providers.RoleUser,
					Blocks: []providers.ContentBlock{providers.TextBlock{Text: CommandText(content.Command.Name, content.Command.Args)}}})
			} else if content.Delivered == DeliveredMidTurn && (content.Source == "" || content.Source == "user") {
				mm := MidTurnMessage(content.Text)
				mm.Blocks = append(folded(), mm.Blocks...)
				out = append(out, mm)
			} else if last := len(out) - 1; last >= 0 && (endsInterrupted(out[last]) ||
				out[last].Role == providers.RoleTool && strings.HasPrefix(content.Text, "<fork-boilerplate>")) {
				// The prompt after a refusal that ended the turn, and a
				// fork's directive after the forking call's results, join
				// the message before them, as in Claude Code's requests.
				out[last].Blocks = append(append(out[last].Blocks, folded()...), userBlocks(content.Source, content.Text, content.Blocks)...)
			} else if content.Delivered != "" {
				out = append(out, providers.Message{Role: providers.RoleUser, Blocks: append(folded(), userBlocks(content.Source, content.Text, content.Blocks)...)})
			} else {
				// Claude Code 2.1.339: the first reminder is a user
				// message of its own; the other reminders and the
				// mentioned images follow in the next one, then the
				// prompt, a reminder followed by text ending in a newline.
				if len(pre) > 0 {
					if _, ok := pre[0].(providers.TextBlock); ok {
						out = append(out, providers.Message{Role: providers.RoleUser, Blocks: pre[:1]})
						pre = pre[1:]
					}
				}
				blocks := append(append([]providers.ContentBlock(nil), pre...), userBlocks(content.Source, content.Text, content.Blocks)...)
				for i := 0; i < len(pre); i++ {
					tb, ok := blocks[i].(providers.TextBlock)
					if _, next := blocks[i+1].(providers.TextBlock); ok && next {
						tb.Text += "\n"
						blocks[i] = tb
					}
				}
				out = append(out, providers.Message{Role: providers.RoleUser, Blocks: blocks})
				notes = content.Command == nil && len(content.MentionNotes) > 0
			}
			images()
			if notes {
				out = appendSystemText(out, strings.Join(content.MentionNotes, "\n\n"))
			}
			closeAssistant()
		case conversation.AssistantMessage:
			flush()
			out = append(out, providers.Message{Role: providers.RoleAssistant,
				Blocks:   []providers.ContentBlock{providers.TextBlock{Text: content.Text}},
				Thinking: content.ThinkingReplay})
			openAssistant, openResp = true, it.ID
		case conversation.ToolCall:
			use := providers.ToolUseBlock{CallID: content.CallID, Name: toolnames.Current(content.Name), Input: toolnames.CurrentInput(content.Name, content.Arguments)}
			last := len(out) - 1
			sameResponse := openAssistant && last >= 0 && out[last].Role == providers.RoleAssistant &&
				(content.ResponseID == "" || openResp == "" || content.ResponseID == openResp)
			if sameResponse {
				out[last].Blocks = append(out[last].Blocks, use)
				if out[last].Thinking == nil {
					out[last].Thinking = content.ThinkingReplay
				}
				if openResp == "" {
					openResp = content.ResponseID
				}
			} else {
				flush()
				out = append(out, providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{use}, Thinking: content.ThinkingReplay})
				openAssistant, openResp = true, content.ResponseID
			}
			pending = append(pending, content.CallID)
		case conversation.ToolResult:
			if synthesized[content.CallID] {
				continue // a late result for a call already closed above
			}
			for i, id := range pending {
				if id == content.CallID {
					pending = append(pending[:i], pending[i+1:]...)
					break
				}
			}
			block := providers.ToolResultBlock{CallID: content.CallID, Content: resultText(content.Output), IsError: content.IsError, Parts: resultParts(content.Parts)}
			if block.IsError && strings.TrimSpace(block.Content) == "" && !block.HasMedia() && content.ExitCode != nil {
				// A command that failed without output, stored before
				// failed results carried their exit code in the text:
				// the empty error result made every later request fail.
				// Its text is rebuilt from the stored fields.
				block.Content = tools.FailedCommandText(*content.ExitCode, content.TimedOut, content.TimeoutMs, "")
			}
			if last := len(out) - 1; last >= 0 && out[last].Role == providers.RoleTool {
				out[last].Blocks = append(out[last].Blocks, block)
			} else {
				out = append(out, providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{block}})
			}
			closeAssistant()
		}
	}
	// Pictures and documents the API refused stay out (mediastrip.go).
	return applyMediaRemovals(items, out)
}

// MissingResultText is the error result given to a stored tool call that
// has no result when the conversation moves on (see HistoryToMessagesWith).
const MissingResultText = "tool call not executed: the turn ended before it returned a result"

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
			Name: d.Name, Description: d.Description, InputSchema: d.InputSchema, Deferred: d.Deferred,
		})
	}
	return out
}

// endsInterrupted reports whether m ends with the record of a refusal
// that ended the turn.
func endsInterrupted(m providers.Message) bool {
	if m.Role != providers.RoleTool && m.Role != providers.RoleUser || len(m.Blocks) == 0 {
		return false
	}
	tb, ok := m.Blocks[len(m.Blocks)-1].(providers.TextBlock)
	return ok && tb.Text == tools.InterruptedForToolUse
}

// userBlocks is a user message's content: one text block, or one per
// block of a multi-block input.
func userBlocks(source, text string, blocks []string) []providers.ContentBlock {
	if len(blocks) < 2 {
		return []providers.ContentBlock{providers.TextBlock{Text: noticeText(source, text)}}
	}
	out := make([]providers.ContentBlock, 0, len(blocks))
	for _, b := range blocks {
		out = append(out, providers.TextBlock{Text: b})
	}
	return out
}
