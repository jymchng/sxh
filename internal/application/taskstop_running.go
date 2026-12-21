package application

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/teams"
)

// taskStopRunning is builtin.TaskStopRunning: what follows TaskStop's
// "No task found with ID: <id>" (Claude Code 2.1.351 to 2.1.353, live
// captures cc-2.1.353/task-stop-unknown). Each list is one sentence,
// left out when empty, in this order:
//
//	Running teammates: <name>@<team>, …
//	Named agents running or waiting: <name>, …
//	Background agents running or waiting: <agent id> (<description>), …
//	Workflow agents running: <agent id> (<label>), …
//
// Items are in launch order. A named background agent is listed by its
// name only and not again among the background agents.
func (s *Services) taskStopRunning(ctx context.Context, sessionID string) []string {
	m := s.Agents()
	if m == nil {
		return nil
	}
	return m.runningForTaskStop(ctx, sessionID)
}

func (m *AgentsModule) runningForTaskStop(ctx context.Context, sessionID string) []string {
	runs, err := m.runs.RunsByParentTx(ctx, m.s.db.SQL(), sessionID)
	if err != nil {
		return nil
	}
	var mates, named, bg, wf []string
	for _, r := range runs {
		child, err := m.s.SessionGet(ctx, r.ChildSessionID)
		if err != nil || child.Status == session.Archived {
			continue
		}
		if v := child.Config[ConfigTeammate]; v != "" {
			// A teammate stays on the team between its turns, until it
			// shuts down.
			m.team.mu.Lock()
			exiting := m.team.exiting[child.ID]
			m.team.mu.Unlock()
			if !exiting {
				team, name, _ := strings.Cut(v, "/")
				mates = append(mates, teams.AgentID(name, team))
			}
			continue
		}
		if r.Status != sqlite.RunRunning {
			continue
		}
		switch {
		case child.Metadata[MetaWorkflowRunID] != "":
			wf = append(wf, r.ChildSessionID+" ("+r.Description+")")
		case child.Metadata[MetaAgentName] != "":
			named = append(named, child.Metadata[MetaAgentName])
		case r.Background:
			bg = append(bg, r.ChildSessionID+" ("+r.Description+")")
		}
	}
	var out []string
	add := func(head string, items []string) {
		if len(items) > 0 {
			out = append(out, head+strings.Join(items, ", "))
		}
	}
	add("Running teammates: ", mates)
	add("Named agents running or waiting: ", named)
	add("Background agents running or waiting: ", bg)
	add("Workflow agents running: ", wf)
	return out
}
