package application

// A child that ends its turn while background work it started is still
// running (a managed shell, a background subagent of its own) stays
// alive: its run is not finished, the parent's log gets one durable
// subagent.waiting, and the run continues with the turn that the work's
// completion notice starts in the child (AGENT-11; Claude Code's
// `● Agent "<description>" is waiting on its own background work`).

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// waitingOf reports the background work childID still runs, or nil when
// there is none. since is the end of the run's last turn.
func (m *AgentsModule) waitingOf(ctx context.Context, childID string) *agents.Waiting {
	w := &agents.Waiting{}
	running := m.childShells(ctx, childID)
	w.Shells = len(running)
	for _, p := range running {
		if p.Name != "" {
			w.Descriptions = append(w.Descriptions, p.Name)
		}
	}
	if runs, err := m.runs.RunsByParentTx(ctx, m.s.db.SQL(), childID); err == nil {
		for _, r := range runs {
			if r.Background && r.Status == sqlite.RunRunning {
				w.Agents++
			}
		}
	}
	if w.Shells+w.Agents == 0 {
		return nil
	}
	w.Since = time.Now().UTC()
	if run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), childID); err == nil && run.ChildTurnID != "" {
		if tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), run.ChildTurnID); err == nil && tr.CompletedAt != nil {
			w.Since = tr.CompletedAt.UTC()
		}
	}
	return w
}

// stopWaitingWork stops the background shells a waiting child started
// (agent.cancel on a run with no active turn), recording the stop as a
// client's. It reports whether any was stopped.
func (m *AgentsModule) stopWaitingWork(ctx context.Context, childID string) bool {
	running := m.childShells(ctx, childID)
	if len(running) == 0 {
		return false
	}
	_ = m.s.db.WithTx(ctx, func(tx *sqlTx) error {
		return m.runs.SetRunStoppedByTx(ctx, tx, childID, StoppedByClient)
	})
	mgr := ProcsOf(m.s)
	for _, p := range running {
		if _, err := mgr.Stop(context.WithoutCancel(ctx), p.ID, "", "stopped with its agent"); err != nil {
			m.s.log.Warn("agents: stop waiting work", "child", childID, "process", p.ID, "err", err)
		}
	}
	return true
}

// stopRunShells stops the background shells childID's agent started
// that still run (a foreground subagent's run ended).
func (m *AgentsModule) stopRunShells(ctx context.Context, childID string) {
	mgr := ProcsOf(m.s)
	for _, p := range m.childShells(ctx, childID) {
		if _, err := mgr.Stop(context.WithoutCancel(ctx), p.ID, "", "stopped with its agent"); err != nil {
			m.s.log.Warn("agents: stop a foreground agent's shell", "child", childID, "process", p.ID, "err", err)
		}
	}
}

// childShells lists the background shells childID's agent started that
// still run.
func (m *AgentsModule) childShells(ctx context.Context, childID string) []*procs.Process {
	mgr := ProcsOf(m.s)
	if mgr == nil {
		return nil
	}
	list, err := mgr.List(ctx, childID)
	if err != nil {
		return nil
	}
	var out []*procs.Process
	for _, p := range list {
		if p.Status == procs.StatusRunning && p.StartedBy == procs.StartedByAgent {
			out = append(out, p)
		}
	}
	return out
}

// onChildShells tells a child's parent which background shells the
// child runs, when one starts or ends: ephemeral subagent.shells
// {child_session_id, shells, processes: [{id, command, name?,
// started_at}]} (the footer's pill counts a subagent's shells and the
// tasks dialog lists them, as Claude Code does).
func (m *AgentsModule) onChildShells(ctx context.Context, env events.Envelope) {
	parent := m.subagentParent(ctx, env.SessionID)
	if parent == "" {
		return
	}
	running := m.childShells(ctx, env.SessionID)
	list := make([]map[string]any, 0, len(running))
	for _, p := range running {
		e := map[string]any{"id": p.ID, "command": p.Command, "started_at": p.StartedAt.UTC().Format(time.RFC3339Nano)}
		if p.Name != "" {
			e["name"] = p.Name
		}
		list = append(list, e)
	}
	m.s.events.Ephemeral(ctx, parent, event.SubagentShells, map[string]any{
		"child_session_id": env.SessionID, "shells": len(running), "processes": list,
	})
}

// enterWaiting records, once per ended turn, that the run of childID
// waits on its background work: durable subagent.waiting in the parent.
func (m *AgentsModule) enterWaiting(ctx context.Context, run *sqlite.SubagentRun, turnID string, w *agents.Waiting) {
	m.mu.Lock()
	if m.waitNoticed[run.ChildSessionID] == turnID {
		m.mu.Unlock()
		return
	}
	m.waitNoticed[run.ChildSessionID] = turnID
	m.mu.Unlock()
	payload := map[string]any{
		"child_session_id": run.ChildSessionID, "call_id": run.ParentCallID, "child_turn_id": turnID,
		"description": run.Description, "shells": w.Shells, "agents": w.Agents,
		"since": w.Since.Format(time.RFC3339Nano), "run": run.Runs, "activity": w.Text(),
		"duration_ms": time.Since(run.StartedAt).Milliseconds(),
	}
	if len(w.Descriptions) > 0 {
		payload["descriptions"] = w.Descriptions
	}
	if err := m.s.events.Durable(ctx, run.ParentSessionID, event.SubagentWaiting, payload); err != nil {
		m.s.log.Warn("agents: subagent.waiting", "child", run.ChildSessionID, "err", err)
	}
	// Claude Code tells the parent's model too (enqueueAgentNotification
	// with Awe(task): a backgrounded agent whose turn completed while a
	// monitor, a workflow or a background shell of its own still runs):
	// a completed <task-notification> whose summary says the agent "is
	// waiting on its own background work", with the turn's text as an
	// interim result. Nothing is sent while the agent waits on agents it
	// started ("fires each time this agent stops with no live background
	// children of its own"). Each later turn that ends in the same state
	// notifies again; the end of the run replaces them.
	if !run.Background || w.Agents > 0 || w.Shells == 0 {
		return
	}
	an := procs.AgentNotice{
		TaskID: run.ChildSessionID, ToolUseID: run.ParentCallID, Description: run.Description,
		Status: procs.TaskCompleted, Waiting: true,
	}
	dur := time.Since(run.StartedAt).Milliseconds()
	if tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), turnID); err == nil {
		if tr.Metadata["source"] == SourceUser {
			return // a person typing into the child reads its answer there
		}
		an.Result = m.boundedResult(strings.TrimSpace(tr.Result), run.ChildSessionID)
		if c := tr.Metadata[MetaFromCallID]; c != "" {
			an.ToolUseID = c
		}
	}
	an.Usage = &procs.AgentUsage{DurationMs: dur}
	if u, known, _ := m.runs.UsageByTurnTx(ctx, m.s.db.SQL(), run.ChildSessionID, turnID); known {
		an.Usage.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
		an.Usage.ToolUses = u.ToolCalls
	}
	notice := procs.AgentNotification(an).XML()
	parentID, childID := run.ParentSessionID, run.ChildSessionID
	m.goAsync(func(actx context.Context) {
		if _, err := m.s.deliverNotice(actx, parentID, notice, SourceSubagent, map[string]string{
			MetaTrigger: TriggerTaskNotification, "child_session_id": childID, "status": "waiting",
		}); err != nil {
			m.s.log.Warn("agents: waiting notice not delivered", "parent", parentID, "child", childID, "err", err)
		}
	})
}

// continuesWaitingRun reports whether a turn starting on a child whose
// run is still open (its previous turn ended while it waited on
// background work) continues that run instead of starting a new one: the
// completion notice of the work it waited on (process exit, monitor, its
// own subagent's notification) or anything else that is not a message
// or user input.
func continuesWaitingRun(t TurnStart) bool {
	return t.Source != SourceUser && t.Source != SourceMessage
}

// onChildProcessExited finishes a waiting run when its last shell ended
// without an exit turn (stopped, or started without notify_on_exit):
// nothing else would end it. When an exit turn follows, that turn's end
// finishes (or keeps waiting) the run.
func (m *AgentsModule) onChildProcessExited(ctx context.Context, env events.Envelope) {
	if m.subagentParent(ctx, env.SessionID) == "" {
		return
	}
	var p struct {
		ProcessID string `json:"process_id"`
	}
	if json.Unmarshal(env.Payload, &p) != nil {
		return
	}
	if mgr := ProcsOf(m.s); mgr != nil && p.ProcessID != "" {
		if rec, err := mgr.Get(ctx, p.ProcessID); err == nil && rec.NotifyOnExit && rec.Status == procs.StatusExited {
			return // the exit turn continues the run
		}
	}
	childID := env.SessionID
	m.goAsync(func(actx context.Context) {
		run, err := m.runs.GetRunTx(actx, m.s.db.SQL(), childID)
		if err != nil || run.Status != sqlite.RunRunning || run.ChildTurnID == "" {
			return
		}
		sess, err := m.s.SessionGet(actx, childID)
		if err != nil || m.activeTurnOf(actx, sess) != nil {
			return
		}
		if q, err := m.s.repos.Turns.QueuedBySessionTx(actx, m.s.db.SQL(), childID); err != nil || len(q) > 0 {
			return
		}
		m.finishRun(actx, childID, run.ChildTurnID, false)
	})
}
