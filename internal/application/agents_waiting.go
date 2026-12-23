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
	// A monitor the child started keeps its run open as a shell does
	// (Claude Code 2.1.346: "Subagents no longer end early, without a
	// result, after starting a Monitor").
	for _, mon := range m.childMonitors(ctx, childID) {
		w.Shells++
		w.Monitors++
		if mon.Description != "" {
			w.Descriptions = append(w.Descriptions, "monitor: "+mon.Description)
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
	monitors := m.childMonitors(ctx, childID)
	if len(running)+len(monitors) == 0 {
		return false
	}
	_ = m.s.db.WithTx(ctx, func(tx *sqlTx) error {
		return m.runs.SetRunStoppedByTx(ctx, tx, childID, StoppedByClient)
	})
	mgr := ProcsOf(m.s)
	for _, mon := range monitors {
		if _, err := mgr.StopMonitor(context.WithoutCancel(ctx), mon.ID, "stopped with its agent"); err != nil {
			m.s.log.Warn("agents: stop waiting work", "child", childID, "monitor", mon.ID, "err", err)
		}
	}
	for _, p := range running {
		if _, err := mgr.Stop(context.WithoutCancel(ctx), p.ID, "", "stopped with its agent"); err != nil {
			m.s.log.Warn("agents: stop waiting work", "child", childID, "process", p.ID, "err", err)
		}
	}
	return true
}

// stopRunShells stops the background shells and the monitors childID's
// agent started that still run (a foreground subagent's run ended;
// Claude Code 2.1.346 stops a monitor "at its caller's final response
// (a synchronous subagent's)").
func (m *AgentsModule) stopRunShells(ctx context.Context, childID string) {
	mgr := ProcsOf(m.s)
	for _, mon := range m.childMonitors(ctx, childID) {
		if _, err := mgr.StopMonitor(context.WithoutCancel(ctx), mon.ID, "its agent gave its final response"); err != nil {
			m.s.log.Warn("agents: stop a foreground agent's monitor", "child", childID, "monitor", mon.ID, "err", err)
		}
	}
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

// childMonitors lists the monitors of childID that are still active.
func (m *AgentsModule) childMonitors(ctx context.Context, childID string) []*procs.Monitor {
	mgr := ProcsOf(m.s)
	if mgr == nil {
		return nil
	}
	list, err := mgr.ListMonitors(ctx, childID)
	if err != nil {
		return nil
	}
	var out []*procs.Monitor
	for _, mon := range list {
		if mon.State == procs.MonitorActive {
			out = append(out, mon)
		}
	}
	return out
}

// monitorEndsWithCaller reports whether sessionID is a subagent that
// its caller waits for: its monitors end with its final response.
func (m *AgentsModule) monitorEndsWithCaller(ctx context.Context, sessionID string) bool {
	run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), sessionID)
	return err == nil && run != nil && run.Status == sqlite.RunRunning && !run.Background
}

// onChildMonitorEnded finishes a waiting run when its last monitor
// ended without a turn of its own (stopped): the end notice of the
// others is a turn, and that turn's end finishes the run.
func (m *AgentsModule) onChildMonitorEnded(ctx context.Context, env events.Envelope) {
	if m.subagentParent(ctx, env.SessionID) == "" {
		return
	}
	m.finishWaitingRunIfIdle(env.SessionID)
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
		} else if isTaskNotice(tr) {
			an.ToolUseID = ""
		}
	}
	an.Usage = &procs.AgentUsage{DurationMs: dur}
	if u, known, _ := m.runs.UsageByTurnTx(ctx, m.s.db.SQL(), run.ChildSessionID, turnID); known {
		_, an.Usage.TotalTokens = m.requestTokens(ctx, run.ChildSessionID)
		an.Usage.ToolUses = m.toolUses(ctx, run.ChildSessionID, u.ToolCalls)
	}
	tn := procs.AgentNotification(an)
	tn.OutputFile = m.agentOutputFile(ctx, run.ChildSessionID)
	blocks := m.noticeBlocks(ctx, run.ParentSessionID, run.ChildSessionID, tn.XML(), an.Result != "")
	parentID, childID := run.ParentSessionID, run.ChildSessionID
	blocks = m.withWords(ctx, parentID, blocks)
	m.goAsync(func(actx context.Context) {
		if _, err := m.s.deliverNoticeBlocks(actx, parentID, blocks, SourceSubagent, map[string]string{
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

// continueWaitingRun binds the run of t's child to t: the notice of
// the work the child waited on continues its run (no new run, no
// second completion notice).
func (m *AgentsModule) continueWaitingRun(ctx context.Context, t TurnStart) {
	if err := m.s.db.WithTx(ctx, func(tx *sqlTx) error {
		return m.runs.SetRunTurnTx(ctx, tx, t.SessionID, t.TurnID)
	}); err != nil {
		m.s.log.Warn("agents: continue waiting run", "child", t.SessionID, "err", err)
	}
	m.signalWaiters(t.SessionID) // a foreground wait follows the run to this turn
}

// noticePending reports whether childID has a turn other than turnID
// that has not ended and continues a waiting run (a notice of its
// background work, queued or starting).
func (m *AgentsModule) noticePending(ctx context.Context, childID, turnID string) bool {
	list, err := m.s.repos.Turns.ListBySessionTx(ctx, m.s.db.SQL(), childID, 0)
	if err != nil {
		return false
	}
	for _, tr := range list {
		if tr.ID != turnID && !turnEnded(tr.Status) && continuesWaitingRun(TurnStart{Source: tr.Metadata["source"]}) {
			return true
		}
	}
	return false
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
		if rec, err := mgr.Get(ctx, p.ProcessID); err == nil {
			if rec.NotifyOnExit && rec.Status == procs.StatusExited {
				return // the exit turn continues the run
			}
			if rec.StartedBy == procs.StartedByMonitor {
				return // its monitor's end follows (onChildMonitorEnded)
			}
		}
	}
	m.finishWaitingRunIfIdle(env.SessionID)
}

// finishWaitingRunIfIdle finishes the open run of childID when no turn
// of it runs or waits (finishRun keeps it open while other work runs).
func (m *AgentsModule) finishWaitingRunIfIdle(childID string) {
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
