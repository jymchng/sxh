package application

// agent.cancel_all: Claude Code's chat:killAgents (Ctrl+X Ctrl+K twice)
// and the Ctrl+C or Esc that stops background work. Claude Code 2.1.354
// tells the model of each stopped agent in a <task-notification> of its
// own (status killed, `Task "<description>" was stopped by the user`),
// all in one turn; the note says what the stop means for the work
// (captures cc-2.1.354/stop-all-agents). Up to 2.1.353 one sentence
// named them all.
//
// The key chord passes passive false (the notices start a turn), Ctrl+C
// passes passive true (they wait for the next turn).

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

// The notes of a stopped agent's notice.
const (
	// StoppedByShortcutNote: "stop all agents" was pressed.
	StoppedByShortcutNote = `The user stopped it by pressing the "stop all agents" shortcut. When told to continue, leave this one off, even if no other work is left. Start it again for a new request that needs it.`
	// StoppedBeforeTurnNote: the stop is told with the user's next
	// message.
	StoppedBeforeTurnNote = `The stop came before this turn began. Leave a stopped agent alone unless the user wants its work to go on. A message from the user such as "continue" or "keep going" means that they do. Then resume it by sending a message to its task ID, instead of starting a new agent, and repeat any message of yours that it may not have read.`
)

// stoppedAgentNotice is the notice of one background agent the user
// stopped with the others.
func (m *AgentsModule) stoppedAgentNotice(ctx context.Context, run *sqlite.SubagentRun, note string) procs.TaskNotification {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	call := run.ParentCallID
	if tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), run.ChildTurnID); err == nil && tr.Metadata[MetaFromCallID] != "" {
		call = tr.Metadata[MetaFromCallID]
	}
	return procs.TaskNotification{
		TaskID: esc.Replace(run.ChildSessionID), ToolUseID: esc.Replace(call), Status: procs.TaskKilled,
		Summary: esc.Replace(`Task "` + strings.Join(strings.Fields(run.Description), " ") + `" was stopped by the user`),
		Body:    "\n<note>" + note + "</note>",
	}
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
	note := StoppedByShortcutNote
	if passive {
		note = StoppedBeforeTurnNote
	}
	var notices, summaries []string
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
			n := m.stoppedAgentNotice(ctx, run, note)
			notices = append(notices, n.XML())
			summaries = append(summaries, `Task "`+run.Description+`" was stopped by the user`)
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
	if len(notices) == 0 {
		return out, nil
	}
	out.Notice = strings.Join(summaries, "\n")
	if passive {
		// Claude Code delivers them with the user's next message, in the
		// frame of a notification that arrives in a human turn.
		for _, n := range notices {
			if err := m.s.holdNotice(ctx, sessionID, procs.NoticeStopped, agent.TaskNotificationInHumanTurnText(n)); err != nil {
				return out, fmt.Errorf("agents: hold the stop notice: %w", err)
			}
		}
		return out, nil
	}
	if len(notices) > 1 {
		for i, n := range notices {
			notices[i] = agent.TaskNotificationText(n)
			if i < len(notices)-1 {
				notices[i] += "\n"
			}
		}
	}
	m.goAsync(func(actx context.Context) {
		if _, err := m.s.deliverNoticeBlocks(actx, sessionID, notices, SourceSubagent, map[string]string{
			MetaTrigger: TriggerTaskNotification, "stopped": strconv.Itoa(len(notices)),
		}); err != nil {
			m.s.log.Warn("agents: stop notices not delivered", "session", sessionID, "err", err)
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
