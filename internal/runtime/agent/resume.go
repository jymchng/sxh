package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/tools"
)

// TurnProgress is what a turn has committed so far, read back from the
// durable conversation (ARCH-18: the transcript is the checkpoint of a
// turn whose execution was lost).
type TurnProgress struct {
	// Pending lists the turn's tool calls without a result, in call
	// order.
	Pending []providers.ToolUseBlock
	// Completed lists the call ids of the turn's tool calls that have a
	// result.
	Completed []string
	// FinalText is set when the turn's last item is an assistant message
	// and no tool call is pending: the model already gave its final
	// answer and only the turn's end was lost.
	FinalText string
	Finished  bool
}

// ProgressOf reads the progress of turnID from a session's items.
func ProgressOf(items []conversation.Item, turnID string) TurnProgress {
	var (
		p       TurnProgress
		order   []string
		calls   = map[string]providers.ToolUseBlock{}
		results = map[string]bool{}
		last    *conversation.Item
	)
	for i := range items {
		it := &items[i]
		if it.TurnID != turnID || IsInnerItem(*it) {
			continue
		}
		var c struct {
			Text      string          `json:"text"`
			CallID    string          `json:"call_id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		switch it.Type {
		case conversation.ToolCall:
			if it.Decode(&c) != nil || c.CallID == "" {
				continue
			}
			if _, seen := calls[c.CallID]; !seen {
				order = append(order, c.CallID)
			}
			calls[c.CallID] = providers.ToolUseBlock{CallID: c.CallID, Name: toolnames.Current(c.Name), Input: toolnames.CurrentInput(c.Name, c.Arguments)}
		case conversation.ToolResult:
			if it.Decode(&c) == nil && c.CallID != "" {
				results[c.CallID] = true
			}
		case conversation.System, conversation.Reasoning:
			continue // never the end of a model response
		}
		last = it
	}
	for _, id := range order {
		if results[id] {
			p.Completed = append(p.Completed, id)
		} else {
			p.Pending = append(p.Pending, calls[id])
		}
	}
	if len(p.Pending) == 0 && last != nil && last.Type == conversation.AssistantMessage {
		var c struct {
			Text string `json:"text"`
		}
		if last.Decode(&c) == nil {
			p.FinalText, p.Finished = c.Text, true
		}
	}
	return p
}

// resumeTurn prepares a resumed turn (TurnRequest.Resume): it runs the
// turn's tool calls still without a result again and records their
// results, so the next model call sees a well-formed history. done is
// true when the turn had already produced its final answer.
func (l *Loop) resumeTurn(ctx context.Context, hooks *Hooks, tr TurnRequest, settings ModelSettings) (final string, done bool, err error) {
	items, err := l.store.History(ctx, tr.SessionID)
	if err != nil {
		return "", false, fmt.Errorf("agent: load history: %w", err)
	}
	prog := ProgressOf(items, tr.TurnID)
	if prog.Finished {
		return prog.FinalText, true, nil
	}
	if len(prog.Pending) == 0 {
		if len(prog.Completed) > 0 {
			return "", false, l.commitResumePrompt(ctx, tr)
		}
		return "", false, nil
	}
	info := TurnInfo{
		SessionID: tr.SessionID, TurnID: tr.TurnID, WorkspacePath: tr.WorkspacePath,
		ProviderName: settings.ProviderName, Model: settings.Model,
	}
	asm, err := l.assemble(ctx, info, settings)
	if err != nil {
		return "", false, err
	}
	var notes []string
	for i, use := range prog.Pending {
		if err := ctx.Err(); err != nil {
			l.abandonCalls(ctx, tr, prog.Pending[i:], "turn cancelled before the tool ran")
			return "", false, err
		}
		out, err := l.runTool(tools.WithTokenCounter(ctx, tokenCounter(settings.Provider, settings.Model)), hooks, info, use, asm.allowed)
		if err != nil {
			l.abandonCalls(ctx, tr, prog.Pending[i:], "turn aborted: "+err.Error())
			return "", false, fmt.Errorf("agent: before tool call: %w", err)
		}
		keep := context.WithoutCancel(ctx)
		if out.IsError && ctx.Err() != nil {
			if out.Data == nil {
				out.Data = map[string]any{}
			}
			out.Data["interrupted"] = true
			interruptedOutput(ctx, &out)
		}
		output, artifact := l.boundOutput(keep, tr.SessionID, out.Output)
		if item, _ := toolResultItem(tr, use.CallID, output, out, artifact); item != nil {
			if err := l.store.CommitMessage(keep, tr.SessionID, tr.TurnID, item); err != nil {
				l.abandonCalls(ctx, tr, prog.Pending[i+1:], "turn aborted: could not record an earlier result")
				return "", false, fmt.Errorf("agent: persist tool result: %w", err)
			}
		}
		if out.SystemNote != "" {
			notes = append(notes, out.SystemNote)
		}
	}
	// The results' system notes follow them (as in the loop).
	for _, n := range notes {
		if err := l.commitSystemNote(context.WithoutCancel(ctx), tr, n); err != nil {
			return "", false, err
		}
	}
	return "", false, l.commitResumePrompt(ctx, tr)
}

// commitResumePrompt records tr.ResumePrompt after the turn's progress
// (nothing without one).
func (l *Loop) commitResumePrompt(ctx context.Context, tr TurnRequest) error {
	if tr.ResumePrompt == "" {
		return nil
	}
	item, err := conversation.New(tr.SessionID, tr.TurnID, conversation.Context, mustJSON(map[string]any{
		"text": tr.ResumePrompt, "source": ContextSourceResume,
	}))
	if err != nil {
		return err
	}
	if err := l.store.CommitMessage(context.WithoutCancel(ctx), tr.SessionID, tr.TurnID, item); err != nil {
		return fmt.Errorf("agent: persist the resume prompt: %w", err)
	}
	return nil
}

// ToolInterruption is implemented by the cancellation cause of a turn
// cut off by something other than its user (a planned daemon restart):
// a tool call it interrupted gets ToolInterrupted as its result instead
// of the bare context error.
type ToolInterruption interface {
	error
	ToolInterrupted() string
}

func interruptedOutput(ctx context.Context, out *tools.Result) {
	var ti ToolInterruption
	if errors.As(context.Cause(ctx), &ti) {
		out.Output = ti.ToolInterrupted()
	}
}
