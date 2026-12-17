package extmodule

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
)

// McpTaskCheckName is Claude Code's deferred tool that reports how a
// background MCP task is going (on by default from 2.1.347; W-08). It is
// offered in interactive sessions only: Claude Code's `-p` tool list
// leaves it out (W-17).
const McpTaskCheckName = "McpTaskCheck"

// mcpTaskCheckHint is the tool's line in the deferred-tools list
// (Claude Code 2.1.351, capture
// cc-2.1.351/r2-gaps-b/mcptaskcheck-tooldef.json).
const mcpTaskCheckHint = "When the user asks how a background MCP task is going, whether it is done, or whether its stop worked, use it to find out, and not TaskGet; never to wait for a task or to poll it."

// Claude Code 2.1.351's description and schema (same capture).
const mcpTaskCheckDescription = "Asks the MCP server one time for the status of a background MCP task, also of one that was stopped. Use it only when the user asks about the task: how it is going, whether it has finished, or whether a stop worked. Never use it to wait for a task or to poll it: the result comes in a task notification."

var mcpTaskCheckSchema = json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"task_id":{"description":"The id of the background task, the same as for TaskStop.","type":"string"}},"required":["task_id"],"additionalProperties":false}`)

// deferredHints are the hints Claude Code writes after a deferred tool's
// name in the deferred-tools list ("<name>: <hint>").
var deferredHints = map[string]string{McpTaskCheckName: mcpTaskCheckHint}

type mcpTaskCheckTool struct{ m *Module }

func (t *mcpTaskCheckTool) Definition() tools.Definition {
	return tools.Definition{
		Name: McpTaskCheckName, Description: mcpTaskCheckDescription, InputSchema: mcpTaskCheckSchema,
		Effects: []tools.Effect{tools.EffectRead},
	}
}

// Summary implements tools.Summarizer (Claude Code's card: "Check MCP
// task(<id>)").
func (t *mcpTaskCheckTool) Summary(input json.RawMessage) string {
	var in struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(input, &in)
	return "Check MCP task(" + in.TaskID + ")"
}

func (t *mcpTaskCheckTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return tools.Result{Output: "Invalid input: " + err.Error(), IsError: true}, nil
	}
	id := strings.TrimSpace(in.TaskID)
	cc, _ := tools.CallFrom(ctx)
	task, ok := t.m.calls.task(id)
	if !ok || (cc.SessionID != "" && task.SessionID != cc.SessionID) {
		// Claude Code 2.1.351's text (capture mcptaskcheck-unknown-id).
		return tools.Result{Output: fmt.Sprintf("Task %s cannot be checked: this conversation does not hold a server's id for a background MCP task with that id.", in.TaskID), IsError: true}, nil
	}
	return tools.Result{Output: taskCheckText(task, time.Now()), Data: map[string]any{
		"task_id": task.ID, "server": task.Server, "tool": task.Tool, "status": task.Status,
	}}, nil
}

// taskCheckText words a task's state. sxh's MCP tasks are calls it
// moved to the background itself, so the answer comes from the daemon
// that runs the call, not from a server-side task.
func taskCheckText(t MCPTask, now time.Time) string {
	secs := func(d time.Duration) int { return int(d.Round(time.Second) / time.Second) }
	switch t.Status {
	case TaskRunning:
		return fmt.Sprintf("MCP task %s (%s) is still running after %ds. Its result comes in a task notification when it completes.", t.ID, t.Description, secs(now.Sub(t.StartedAt)))
	case TaskStopped:
		return fmt.Sprintf("MCP task %s (%s) was stopped.", t.ID, t.Description)
	case TaskFailed:
		out := fmt.Sprintf("MCP task %s (%s) failed after %ds", t.ID, t.Description, secs(t.ended().Sub(t.StartedAt)))
		if t.Error != "" {
			out += ": " + t.Error
		}
		return out + "."
	default:
		return fmt.Sprintf("MCP task %s (%s) completed after %ds; its result came in a task notification.", t.ID, t.Description, secs(t.ended().Sub(t.StartedAt)))
	}
}

func (t MCPTask) ended() time.Time {
	if t.EndedAt != nil {
		return *t.EndedAt
	}
	return time.Now()
}
