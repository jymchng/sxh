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
	res := m.runTaskHooks(ctx, snap, hookRun{log: sessionID}, sessionID, event, t)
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

// runTaskHooks runs the hooks of a task event for a session. The input
// carries teammate_name and team_name when the session is an agent-team
// teammate, and neither otherwise: Claude Code passes its teammate
// context's agent name and team name (2.1.337 bundle: kD() and vp() in
// the TaskCreate and TaskUpdate calls), which the lead's own conversation
// and a plain subagent do not have (both fields are optional in its hook
// input schema).
func (m *Module) runTaskHooks(ctx context.Context, snap *snapshot, hr hookRun, sessionID, event string, t tasks.Task) hooks.Result {
	payload := hooks.Payload{SessionID: sessionID, TurnID: hr.turnID, TaskID: t.ID, TaskSubject: t.Subject, TaskDescription: t.Description}
	if parent, agentType, ok := m.subagentOf(ctx, sessionID); ok {
		payload.SessionID, payload.AgentID, payload.AgentType = parent, sessionID, agentType
	}
	if ag := m.app.Agents(); ag != nil {
		if team, name, ok := ag.TeammateOf(ctx, sessionID); ok {
			payload.TeammateName, payload.TeamName = name, team
		}
	}
	return m.run(ctx, snap, hr, event, "", snap.workspace, payload)
}
