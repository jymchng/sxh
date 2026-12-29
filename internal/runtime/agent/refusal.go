package agent

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
)

// A response the model's safety classifiers stopped (stop reason
// "refusal"), as Claude Code 2.1.354 handles it (OWN-106, D354-24;
// docs/cc-parity/captures/cc-2.1.354/print): once per turn the model is
// asked to go on with a note about it; the next refusal ends the turn
// with an API error message. What the refused response said stays in the
// conversation, and its tool calls get a result that says they did not
// run. A prompt that was only ever refused is withdrawn when the user
// sends the next one (WithdrawnContent).

// EnvDisableRefusalRetry ends the turn at the first refusal.
const EnvDisableRefusalRetry = "CLAUDE_CODE_DISABLE_REFUSAL_RETRY"

// ContextSourceRefusal is the source of the context item carrying
// RefusalNudgeText.
const ContextSourceRefusal = "refusal_retry"

// Kinds of the system items a refusal leaves.
const (
	// SystemKindRefusalRetry: the model is asked once more.
	SystemKindRefusalRetry = "refusal_retry"
	// SystemKindPromptWithdrawn: a refused prompt is out of the
	// conversation the model sees (field "withdrawn_turn").
	SystemKindPromptWithdrawn = "blocked_prompt_withdrawn"
)

const (
	// RefusalNudge is what the model is told about its refused response
	// (sent in a <system-reminder>).
	RefusalNudge = "Your response above was stopped by a safety classifier — this is not a tool or API error. The rest of it was withheld, and tool calls in it that had not finished did not run. Do not produce that content again, even reworded."
	// RefusalNudgeText is RefusalNudge as the request carries it.
	RefusalNudgeText = "<system-reminder>\n" + RefusalNudge + "\n</system-reminder>"
	// RefusedCallText is the result of a refused response's tool call.
	RefusedCallText = "Not run: the response that made this tool call was stopped by a safety classifier."
	// PromptWithdrawnText stands for a withdrawn prompt.
	PromptWithdrawnText = "<system-reminder>\nA message from the user stood here. A safety check blocked it before it was answered, and the user saw an error. It is left out so that the conversation can go on. It may have answered a question of yours or set a limit, so ask before an action that is hard to undo. If the user refers to it, tell them that it was blocked and that you can't see it.\n</system-reminder>\n"
	// PromptWithdrawnNotice tells the user.
	PromptWithdrawnNotice = "Claude no longer sees what you sent that got the error. Repeat anything you still need. If messages keep getting flagged, rewind further back."
)

// DataRefusedResponse marks the result of a call of a refused response
// (item field "refused_response").
const DataRefusedResponse = "refused_response"

// RefusalRetryNotice is the line the user sees when the model is asked
// once more; model is its display name.
func RefusalRetryNotice(model string) string {
	return model + "'s safeguards stopped the response above · continuing once with that noted"
}

// WithdrawnContent is the content of the system item that withdraws the
// prompt of a refused turn from the conversation the model sees.
func WithdrawnContent(turnID string) map[string]any {
	return map[string]any{"text": PromptWithdrawnNotice, "level": "glyph_notice", "kind": SystemKindPromptWithdrawn, "withdrawn_turn": turnID}
}

// refusedCalls gives every tool call of a refused response its result.
// Only the call that hands over the run's structured output is run: it
// has no effect but the answer itself, and Claude Code has run it by the
// time the refusal arrives. structured reports that it was accepted.
func (l *Loop) refusedCalls(ctx context.Context, hooks *Hooks, tr TurnRequest, info TurnInfo, res *ModelResult, uses []providers.ToolUseBlock, allowed map[string]tools.Definition) (results []providers.ContentBlock, structured bool, err error) {
	text := res.Message.Text()
	for i, use := range uses {
		msg := res.Message
		if text != "" || i > 0 {
			msg.Thinking = nil // stored with the response's first item
		}
		item, ierr := toolCallItem(tr, res.ItemID, use, msg, use.Name != "Bash" || l.inputOK(use))
		if ierr != nil {
			continue
		}
		if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
			return nil, false, fmt.Errorf("agent: persist tool call: %w", err)
		}
	}
	for _, use := range uses {
		out := tools.Result{Output: RefusedCallText, IsError: true, NotRun: true, Data: map[string]any{DataRefusedResponse: true}}
		if use.Name == StructuredOutputName {
			if r, rerr := l.runTool(ctx, hooks, info, use, allowed); rerr == nil {
				out = r
				structured = structured || !r.IsError
			}
		}
		if item, _ := toolResultItem(tr, use.CallID, out.Output, out, nil); item != nil {
			if err := l.store.CommitMessage(context.WithoutCancel(ctx), tr.SessionID, tr.TurnID, item); err != nil {
				return nil, false, fmt.Errorf("agent: persist tool result: %w", err)
			}
		}
		results = append(results, providers.ToolResultBlock{CallID: use.CallID, Content: out.Output, IsError: out.IsError})
	}
	return results, structured, nil
}

// StructuredOutputName is the tool that takes a run's structured output
// (--json-schema, a workflow agent's schema).
const StructuredOutputName = "StructuredOutput"

// noteRefusal stores the notice and the message that ask the model to
// go on after a refused response.
func (l *Loop) noteRefusal(ctx context.Context, tr TurnRequest, provider, model string, res *ModelResult) error {
	name := model
	if l.cfg.ModelName != nil {
		if n := l.cfg.ModelName(provider, model); n != "" {
			name = n
		}
	}
	for _, it := range []struct {
		typ     conversation.ItemType
		content map[string]any
	}{
		{conversation.System, map[string]any{"text": RefusalRetryNotice(name), "level": "glyph_notice", "kind": SystemKindRefusalRetry, "refused_message_id": res.Message.ID}},
		{conversation.Context, map[string]any{"text": RefusalNudgeText, "source": ContextSourceRefusal, "refused_message_id": res.Message.ID}},
	} {
		item, err := conversation.New(tr.SessionID, tr.TurnID, it.typ, mustJSON(it.content))
		if err != nil {
			return err
		}
		if err := l.store.CommitMessage(ctx, tr.SessionID, tr.TurnID, item); err != nil {
			return fmt.Errorf("agent: persist refusal retry: %w", err)
		}
	}
	return nil
}

// turnMark is where a turn starts in the mapped messages.
type turnMark struct {
	id    string
	start int
	// last is the number of blocks the message before start had: a
	// later item may have joined it.
	last int
}

// markTurn notes the first item of a turn (historyMapper.turns).
func (m *historyMapper) markTurn(it conversation.Item) {
	if n := len(m.turns); it.TurnID == "" || n > 0 && m.turns[n-1].id == it.TurnID {
		return
	}
	t := turnMark{id: it.TurnID, start: len(m.out)}
	if t.start > 0 {
		t.last = len(m.out[t.start-1].Blocks)
	}
	if m.turns = append(m.turns, t); len(m.turns) > 4 {
		m.turns = append([]turnMark(nil), m.turns[1:]...)
	}
}

// withdraw takes the messages of a refused turn out of the mapped
// history. Its announcements to the model stay, after the prompt that
// follows, and that prompt says that a message is missing.
func (m *historyMapper) withdraw(it conversation.Item) {
	var c struct {
		Kind string `json:"kind"`
		Turn string `json:"withdrawn_turn"`
	}
	if it.Decode(&c) != nil || c.Kind != SystemKindPromptWithdrawn || c.Turn == "" {
		return
	}
	at := -1
	for i, t := range m.turns {
		if t.id == c.Turn {
			at = i
		}
	}
	if at < 0 || at+1 >= len(m.turns) {
		return // compacted away, or no prompt followed
	}
	from, to := m.turns[at], m.turns[at+1].start
	if from.start > len(m.out) || to > len(m.out) || from.start > to {
		return
	}
	prompt := -1
	for i := to; i < len(m.out); i++ {
		if m.out[i].Role == providers.RoleUser {
			prompt = i
			break
		}
	}
	if prompt < 0 {
		return
	}
	out := append([]providers.Message(nil), m.out[:from.start]...)
	if n := len(out) - 1; n >= 0 && from.last < len(out[n].Blocks) {
		out[n].Blocks = append([]providers.ContentBlock(nil), out[n].Blocks[:from.last]...)
	}
	var told []providers.ContentBlock
	for _, msg := range m.out[from.start:to] {
		if msg.Role == providers.RoleSystem {
			told = append(told, msg.Blocks...)
		}
	}
	m.turns = append([]turnMark(nil), m.turns[at+1:]...)
	m.turns[0].start = len(out)
	if n := len(out); n > 0 {
		m.turns[0].last = len(out[n-1].Blocks)
	}
	for i := to; i < len(m.out); i++ {
		msg := m.out[i]
		if i == prompt {
			msg.Blocks = append([]providers.ContentBlock{providers.TextBlock{Text: PromptWithdrawnText}}, msg.Blocks...)
		}
		out = append(out, msg)
		if i == prompt && len(told) > 0 {
			if i+1 < len(m.out) && m.out[i+1].Role == providers.RoleSystem {
				told = append(told, m.out[i+1].Blocks...)
				i++
			}
			out = append(out, providers.Message{Role: providers.RoleSystem, Blocks: told})
		}
	}
	m.out, m.lead = out, 0
}

// refusalReplied reports whether the turn had a response that was not
// refused before its last one.
func refusalReplied(iteration, refusals int) bool { return iteration > refusals }
