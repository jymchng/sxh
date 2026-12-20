package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/domain/agent"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
)

// Code Mode (docs/protocol/code-mode.md): the inner calls of a REPL
// script take the model's own tool path (runTool: the mods' tool.call
// hooks, PreToolUse, ExecuteCall with the permission gate and its
// prompts, PostToolUse) under the inner tool's name. Each is recorded as
// a tool_call and a tool_result item carrying parent_call_id (the REPL
// call), streamed live like any call, and left out of the provider
// history: the model reads the REPL call's own result.

// ParentCallKey is the content key of an inner call's items.
const ParentCallKey = tools.DataParentCallID

// nestedRunner is the runner of the inner calls of the tool call parent.
func (l *Loop) nestedRunner(hooks *Hooks, info TurnInfo, parent string) tools.NestedRunner {
	var n atomic.Int64
	return func(ctx context.Context, c tools.NestedCall) tools.NestedOutcome {
		id := fmt.Sprintf("toolu_cc_%s_%d", strings.TrimPrefix(parent, "toolu_"), n.Add(1))
		name := c.Definition.Name
		input := c.Input
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		use := providers.ToolUseBlock{CallID: id, Name: name, Input: input}
		keep := context.WithoutCancel(ctx)
		ctx = tools.WithParentCall(ctx, parent)
		l.store.Ephemeral(keep, info.SessionID, event.ToolStarted, map[string]any{
			"turn_id": info.TurnID, "iteration": info.Iteration, "call_id": id, "name": name,
			"streamed": false, ParentCallKey: parent,
		})
		l.store.Ephemeral(keep, info.SessionID, event.AgentProgress, shellProgress(use, map[string]any{
			"phase": agent.PhaseToolCall, "tool": name, "call_id": id, "turn_id": info.TurnID,
			"summary": ToolUseSummary(name, input), ParentCallKey: parent,
		}))
		if item, err := conversation.New(info.SessionID, info.TurnID, conversation.ToolCall, mustJSON(map[string]any{
			"call_id": id, "name": name, "arguments": input, ParentCallKey: parent,
		})); err == nil {
			_ = l.store.CommitMessage(keep, info.SessionID, info.TurnID, item)
		}
		res, changed, err := l.runToolChanged(ctx, hooks, info, use, map[string]tools.Definition{name: c.Definition})
		if err != nil {
			res = tools.Result{Output: "tool execution aborted: " + err.Error(), IsError: true, NotRun: true}
		}
		if res.IsError && ctx.Err() != nil && !UserInterrupted(ctx) {
			stoppedOutput(ctx, name, &res)
		} else if res.IsError && ctx.Err() != nil {
			if res.Data == nil {
				res.Data = map[string]any{}
			}
			res.Data["interrupted"] = true
		}
		output, artifact := l.boundOutput(keep, info.SessionID, res.Output)
		tr := TurnRequest{SessionID: info.SessionID, TurnID: info.TurnID}
		if item, _ := toolResultItem(tr, id, output, res, artifact); item != nil {
			var content map[string]any
			if json.Unmarshal(item.Content, &content) == nil {
				content[ParentCallKey] = parent
				item.Content = mustJSON(content)
			}
			_ = l.store.CommitMessage(keep, info.SessionID, info.TurnID, item)
		}
		return tools.NestedOutcome{Result: res, CallID: id, HookChanged: changed}
	}
}

// IsInnerItem reports whether a stored item belongs to an inner call of a
// REPL script (content parent_call_id).
func IsInnerItem(it conversation.Item) bool {
	if it.Type != conversation.ToolCall && it.Type != conversation.ToolResult {
		return false
	}
	if !strings.Contains(string(it.Content), `"`+ParentCallKey+`"`) {
		return false
	}
	var c struct {
		Parent string `json:"parent_call_id"`
	}
	return json.Unmarshal(it.Content, &c) == nil && c.Parent != ""
}
