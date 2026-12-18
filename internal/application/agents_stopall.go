package application

// agent.cancel_all: Claude Code's chat:killAgents (Ctrl+X Ctrl+K twice)
// and the Esc that stops background work. Bundle 2.1.337: every agent is
// marked notified before it is killed, so none sends its own
// `Agent "<d>" was stopped by user` notice; one harness notice names
// them all:
//
//	let ts=ks.length===1?`Background agent "${ks[0]}" was stopped by the user.`
//	  :`${ks.length} background agents were stopped by the user: ${ks.map((Gr)=>`"${Gr}"`).join(", ")}.`;
//	Co.enqueuePendingNotification({…,value:ts,mode:"task-notification",rowSource:"harness",
//	  skipAttachments:!0,...Bs&&{passive:!0,priority:"next"}})
//
// The key chord passes passive false (the notice starts a turn), Esc
// passes passive true (the notice waits for the next turn).

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// StoppedAgentsText is Claude Code's grouped notice of the background
// agents the user stopped in one action; "" for none.
func StoppedAgentsText(descriptions []string) string {
	switch len(descriptions) {
	case 0:
		return ""
	case 1:
		return `Background agent "` + descriptions[0] + `" was stopped by the user.`
	}
	quoted := make([]string, len(descriptions))
	for i, d := range descriptions {
		quoted[i] = `"` + d + `"`
	}
	return strconv.Itoa(len(descriptions)) + " background agents were stopped by the user: " + strings.Join(quoted, ", ") + "."
}

// CancelAllResult is the result of agent.cancel_all.
type CancelAllResult struct {
	SessionID string   `json:"session_id"`
	Stopped   []string `json:"stopped"`
	Notice    string   `json:"notice,omitempty"`
	// Row: the session's conversation got the `Background agents
	// stopped` row (a client then draws none of its own).
	Row bool `json:"row,omitempty"`
}

// AgentsKilledText is the row Claude Code writes when the user stops the
// background agents (system subtype agents_killed, error colour).
const AgentsKilledText = "Background agents stopped"

func (m *AgentsModule) markGroupStopped(childID string, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.groupStopped == nil {
		m.groupStopped = map[string]bool{}
	}
	if on {
		m.groupStopped[childID] = true
	} else {
		delete(m.groupStopped, childID)
	}
}

func (m *AgentsModule) takeGroupStopped(childID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	ok := m.groupStopped[childID]
	delete(m.groupStopped, childID)
	return ok
}

// CancelAll stops every running subagent below a session on behalf of a
// client and tells the session's agent once. passive holds the notice
// for the session's next turn; otherwise it is delivered like a task
// notification (a turn starts when the session is idle).
func (m *AgentsModule) CancelAll(ctx context.Context, sessionID string, passive bool) (*CancelAllResult, error) {
	return m.cancelAll(ctx, sessionID, passive, true)
}

// cancelAll is CancelAll; row writes the `Background agents stopped`
// row into the session's conversation.
func (m *AgentsModule) cancelAll(ctx context.Context, sessionID string, passive, row bool) (*CancelAllResult, error) {
	if _, err := m.s.SessionGet(ctx, sessionID); err != nil {
		return nil, err
	}
	kids, err := m.descendants(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := &CancelAllResult{SessionID: sessionID, Stopped: []string{}}
	var running []*sqlite.SubagentRun
	for _, k := range kids {
		if k.Kind != session.KindSubagent {
			continue
		}
		if run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), k.ID); err == nil && run.Status == sqlite.RunRunning {
			running = append(running, run)
		}
	}
	// In the order the agents were started, as Claude Code's task list.
	sort.SliceStable(running, func(i, j int) bool { return running[i].StartedAt.Before(running[j].StartedAt) })
	var descriptions []string
	for _, run := range running {
		k := struct{ ID string }{run.ChildSessionID}
		m.markGroupStopped(k.ID, true)
		cancelled, _, err := m.Cancel(ctx, k.ID)
		if err != nil || !cancelled {
			m.markGroupStopped(k.ID, false)
			if err != nil {
				m.s.log.Warn("agents: cancel_all", "child", k.ID, "err", err)
			}
			continue
		}
		out.Stopped = append(out.Stopped, k.ID)
		if run.Background {
			descriptions = append(descriptions, run.Description)
		}
	}
	if len(out.Stopped) > 0 && row {
		// Claude Code's onAgentsKilled: one row, whatever was stopped.
		if err := m.s.AppendHookRow(ctx, sessionID, "", map[string]any{
			"text": AgentsKilledText, "level": "glyph_error", "subtype": "agents_killed",
		}); err != nil {
			m.s.log.Warn("agents: cancel_all row", "session", sessionID, "err", err)
		} else {
			out.Row = true
		}
	}
	text := StoppedAgentsText(descriptions)
	if text == "" {
		return out, nil
	}
	out.Notice = text
	if passive {
		// Claude Code delivers it with the user's next message, in the
		// frame of a notification that arrives in a human turn.
		if err := m.s.holdNotice(ctx, sessionID, procs.NoticeStopped, agent.TaskNotificationInHumanTurnText(text)); err != nil {
			return out, fmt.Errorf("agents: hold the stop notice: %w", err)
		}
		return out, nil
	}
	m.goAsync(func(actx context.Context) {
		if _, err := m.s.deliverNotice(actx, sessionID, agent.TaskNotificationText(text), SourceSubagent, map[string]string{
			MetaTrigger: TriggerTaskNotification, "stopped": strconv.Itoa(len(descriptions)),
		}); err != nil {
			m.s.log.Warn("agents: grouped stop notice not delivered", "session", sessionID, "err", err)
		}
	})
	return out, nil
}

// StopSessionWork stops what a session runs besides its turn when the
// user stops it from an agents view (turn.cancel {stop: true}): Claude
// Code 2.1.351's Ctrl+X ends the session's worker process, and with it
// the background agents, background shells, monitors and wake-ups that
// ran in it (probe 2026-12-18: a session whose background agent ran
// reads `∙ stopped`, its worker gone; docs/cc-parity/captures/
// cc-2.1.351/hubfollow). Nothing starts a turn and nothing is written
// into the conversation; the agent learns of the stopped tasks with the
// user's next message (held notices).
func (m *AgentsModule) StopSessionWork(ctx context.Context, sessionID string) error {
	if _, err := m.cancelAll(ctx, sessionID, true, false); err != nil {
		return err
	}
	if mgr := ProcsOf(m.s); mgr != nil {
		for _, mon := range m.childMonitors(ctx, sessionID) {
			if _, err := mgr.StopMonitorByUser(context.WithoutCancel(ctx), mon.ID); err != nil {
				m.s.log.Warn("agents: stop a monitor with its session", "session", sessionID, "monitor", mon.ID, "err", err)
			}
		}
		for _, p := range m.childShells(ctx, sessionID) {
			if _, err := mgr.StopByUser(context.WithoutCancel(ctx), p.ID, ""); err != nil {
				m.s.log.Warn("agents: stop a shell with its session", "session", sessionID, "process", p.ID, "err", err)
			}
		}
	}
	if _, err := m.s.CancelWakeups(ctx, sessionID); err != nil {
		m.s.log.Warn("agents: cancel wake-ups with the session", "session", sessionID, "err", err)
	}
	return nil
}
