package extmodule

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// noticeSubagentStart is the notice kind of the SubagentStart hooks'
// context.
const noticeSubagentStart = "hook_subagent_start"

// setSubagentStartContext keeps what the SubagentStart hooks of a
// subagent's latest start said (nothing clears it).
func (m *Module) setSubagentStartContext(sessionID string, texts []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(texts) == 0 {
		delete(m.subagentStart, sessionID)
		return
	}
	if m.subagentStart == nil {
		m.subagentStart = map[string]string{}
	}
	m.subagentStart[sessionID] = strings.Join(texts, "\n\n")
}

// subagentStartNotice gives a subagent its SubagentStart hooks'
// context whenever its history does not hold it: at its first start,
// and again after a compaction dropped it. A subagent that is resumed
// with the context still in its history is not told twice (Claude Code
// 2.1.337: hookContextCarried).
func (m *Module) subagentStartNotice(_ context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if announced != "" {
		return "", announced, nil
	}
	m.mu.Lock()
	text := m.subagentStart[info.SessionID]
	m.mu.Unlock()
	if text == "" {
		return "", announced, nil
	}
	return text, "1", nil
}

// stopHookWork is the background_tasks and session_crons of a Stop or
// SubagentStop hook's input (EXT-24): the background work in flight and
// the schedules that will wake the sessions, without repeats.
func (m *Module) stopHookWork(ctx context.Context, sessionIDs ...string) ([]hooks.BackgroundTask, []hooks.SessionCron) {
	tasks, schedules := []hooks.BackgroundTask{}, []hooks.SessionCron{}
	seen := map[string]bool{}
	for _, id := range sessionIDs {
		work, crons := m.app.StopHookWork(ctx, id)
		for _, w := range work {
			key, _ := w["id"].(string)
			if key != "" && seen["t"+key] {
				continue
			}
			seen["t"+key] = true
			tasks = append(tasks, w)
		}
		for _, c := range crons {
			key, _ := c["id"].(string)
			if key != "" && seen["c"+key] {
				continue
			}
			seen["c"+key] = true
			schedules = append(schedules, c)
		}
	}
	return tasks, schedules
}

// RunSideAgentStop runs the SubagentStop hooks for an internal side
// agent of a session: a side question (/btw), a prompt suggestion or a
// recap, which Claude Code runs as agents of their own, without an
// agent type. Nothing a hook answers changes the side agent's result,
// as in Claude Code 2.1.337: the three run as forks with maxTurns: 1
// (/btw, `G` prompt_suggestion, away_summary), so a blocking hook meets
// the turn limit (`if(I&&lt>I)` yields max_turns_reached and ends, the
// block is dropped: "[stop-hooks] Turn-end reaction hook block
// discarded"), continue: false ends a run whose answer is already
// written (reason stop_hook_prevented), and additional context is
// attached to a conversation no model call follows.
// It implements application.SideAgentHooks.
func (m *Module) RunSideAgentStop(ctx context.Context, sessionID, agentID, lastMessage string) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.SubagentStop, "")) == 0 {
		return
	}
	active := false
	tasks, schedules := m.stopHookWork(ctx, sessionID)
	m.run(ctx, snap, hookRun{log: sessionID}, hooks.SubagentStop, "", snap.workspace, hooks.Payload{
		SessionID: sessionID, StopHookActive: &active, LastMessage: clipText(lastMessage, 64<<10),
		AgentID: agentID, BackgroundTasks: &tasks, SessionCrons: &schedules,
	})
}
