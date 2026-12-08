package extmodule

import (
	"context"

	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/tasks"
)

// RunTaskHooks runs a session's TaskCreated or TaskCompleted hooks for a
// task (Claude Code 2.1.337's goi and qdo) and returns the messages of
// the hooks that blocked: exit code 2 stops the task's creation or
// completion and its stderr goes to the model.
func (m *Module) RunTaskHooks(ctx context.Context, sessionID, event string, t tasks.Task) []string {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, event, "")) == 0 {
		return nil
	}
	payload := hooks.Payload{SessionID: sessionID, TaskID: t.ID, TaskSubject: t.Subject, TaskDescription: t.Description}
	if parent, agentType, ok := m.subagentOf(ctx, sessionID); ok {
		payload.SessionID, payload.AgentID, payload.AgentType = parent, sessionID, agentType
	}
	res := m.run(ctx, snap, hookRun{log: sessionID}, event, "", snap.workspace, payload)
	var out []string
	for _, o := range res.Outcomes {
		if o.Blocked {
			msg := o.Stderr
			if msg == "" {
				msg = o.Message
			}
			out = append(out, msg)
		}
	}
	return out
}
