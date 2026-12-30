package extmodule

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/tools"
)

// An MCP call moved to the background for a message sent now (Claude
// Code 2.1.351 to 2.1.353, live: docs/cc-parity/captures/cc-2.1.353/
// mcp-send-now). Ctrl+X Ctrl+S while an MCP call runs does not cut the
// call: it becomes an MCP task, the tool returns at once with
// movedForMessageResult, and the message reaches the model in the same
// turn. The task's end comes as a <task-notification> (taskNotice); the
// model stops it with TaskStop, the user from the task list.
//
// With background tasks off (CLAUDE_CODE_DISABLE_BACKGROUND_TASKS)
// nothing moves, and send now cuts the turn as Esc does.

// movableForMessage reports whether the session's MCP calls can move to
// the background for a message sent now: background tasks are on, MCP
// tasks are not turned off (CLAUDE_CODE_DISABLE_MCP_TASKS), and the
// session is not a subagent other than a fork (whose calls stay in the
// foreground, as for the auto-background rule).
func (m *Module) movableForMessage(ctx context.Context, sessionID string) bool {
	if sessionID == "" || m.app == nil || m.app.BackgroundTasksDisabled(sessionID) {
		return false
	}
	if application.EnvTruthy(m.app.SessionEnvLookup(ctx, sessionID), envDisableMCPTasks) {
		return false
	}
	if _, typ, sub := m.subagentOf(ctx, sessionID); sub && typ != agents.Fork {
		return false
	}
	return true
}

// MoveMCPCall asks the session's running MCP call callID to move to the
// background now (application.MCPCallMover: send now). It reports
// whether the call was found and can move; the call then returns
// movedForMessageResult. A call that waits for a person's answer to an
// elicitation stays in the foreground.
func (m *Module) MoveMCPCall(ctx context.Context, sessionID, callID string) bool {
	if callID == "" || !m.movableForMessage(ctx, sessionID) {
		return false
	}
	c := &m.calls
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, list := range c.inflight {
		for _, ref := range list {
			if ref.sessionID != sessionID || ref.callID != callID {
				continue
			}
			if ref.elicits > 0 {
				return false
			}
			select {
			case ref.move <- struct{}{}:
			default: // already asked
			}
			return true
		}
	}
	return false
}

var _ application.MCPCallMover = (*Module)(nil)

// movedForMessageResult is the tool result of a call moved for a
// message (Claude Code 2.1.353's text; its last sentence reads "it does
// not survive exiting this session" there, where a session's tasks end
// with the Claude Code process: sxh's end with the daemon, as the
// auto-background text says).
func movedForMessageResult(t *mcpTool, task *MCPTask) tools.Result {
	text := fmt.Sprintf("MCP tool %q was moved to the background as task %s so that a message that arrived while it was running can reach you; "+
		"it was not interrupted and keeps running; you'll receive a notification with the result when it completes. "+
		"You can keep working in the meantime. To stop it, use %s with task_id %q. Note: it does not survive a restart of sxh-daemon.",
		task.Description, task.ID, "TaskStop", task.ID)
	return tools.Result{Output: text, Parts: []tools.Part{{Type: tools.PartText, Text: text}}, Data: map[string]any{
		"server": t.server, "tool": t.tool.Name, "mcp_task_id": task.ID, "moved_to_background": true,
		"for_message": true,
	}}
}

// taskNotification is Claude Code 2.1.353's notice of an MCP task's end
// (live): status and summary, then the result. A failed task's result
// starts with "Task failed: ".
func taskNotification(t MCPTask, output string, callErr error) procs.TaskNotification {
	n := procs.TaskNotification{TaskID: t.ID}
	switch t.Status {
	case TaskFailed:
		n.Status = procs.TaskFailed
		n.Summary = fmt.Sprintf("MCP task %s (%s) failed.", t.ID, t.Description)
		if callErr != nil {
			output = oneLineText(callErr.Error(), 2000)
			if errors.Is(callErr, mcp.ErrClosed) {
				// The server went away during the call (2.1.358, live,
				// probe oddendless/mcpdie); how it ended is in the log.
				output = "Connection closed"
			}
		}
		output = "Task failed: " + output
	default:
		n.Status = procs.TaskCompleted
		n.Summary = fmt.Sprintf("MCP task %s (%s) completed.", t.ID, t.Description)
	}
	n.Body = "\n<result>\n" + closeTagSafe(output) + "\n</result>"
	return n
}

// closeTagSafe keeps a result from ending its own notification.
func closeTagSafe(s string) string {
	return strings.ReplaceAll(s, "</task-notification>", "&lt;/task-notification>")
}

// stoppedTaskNotification is Claude Code 2.1.353's notice of an MCP
// task the user stopped from the task list (live). It starts no turn:
// the model reads it with the user's next message.
func stoppedTaskNotification(t MCPTask) procs.TaskNotification {
	return procs.TaskNotification{
		TaskID: t.ID, ToolUseID: t.CallID, Status: procs.TaskKilled,
		Summary: fmt.Sprintf("Task %q was stopped by the user. No result will follow. The MCP server may already have done some of the work, or may still finish it.", t.Description),
		Body:    "\n<note>When told to continue, leave this one off, even if no other work is left. Start it again for a new request that needs it.</note>",
	}
}

// taskStoppedText is TaskStop's answer for an MCP task (Claude Code
// 2.1.353, live: the "message" of its result).
func taskStoppedText(t MCPTask) string {
	return fmt.Sprintf("Task %s (“%s”) is stopped. Cancellations are fire and forget, so there is no confirmation from the MCP server, and it may already have done some of the work. Only check on it if the user asks.", t.ID, t.Description)
}
