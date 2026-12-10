package application

// agent.background and agent.foreground: moving a running child between
// the foreground (the parent's task call waits for it) and the
// background (the parent goes on and is notified when it finishes).
// Claude Code: Ctrl+B backgrounds a running agent (BG-06, AGENT-02);
// `f` in the tasks dialog foregrounds one (AGENT-07).

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// MoveResult is the result of agent.background / agent.foreground.
type MoveResult struct {
	SessionID string `json:"session_id"`
	// Moved is false when the child already was where it was asked to go,
	// or its run is not running (Status then says how it ended).
	Moved      bool   `json:"moved"`
	Background bool   `json:"background"`
	Status     string `json:"status"`
}

func (m *AgentsModule) runningRun(ctx context.Context, childID string) (*sqlite.SubagentRun, error) {
	sess, err := m.s.SessionGet(ctx, childID)
	if err != nil {
		return nil, err
	}
	if sess.Kind != session.KindSubagent {
		return nil, fmt.Errorf("%w: session %s is not a subagent session", errInvalid, childID)
	}
	return m.runs.GetRunTx(ctx, m.s.db.SQL(), childID)
}

// Background moves a running foreground child to the background: the
// parent's waiting task call returns at once (`moved to the background`)
// and the parent is notified when the child finishes, as for a child
// started with run_in_background. Durable subagent.backgrounded in the
// parent.
func (m *AgentsModule) Background(ctx context.Context, childID, clientID string) (*MoveResult, error) {
	run, err := m.runningRun(ctx, childID)
	if err != nil {
		return nil, err
	}
	out := &MoveResult{SessionID: childID, Background: run.Background, Status: run.Status}
	if run.Status != sqlite.RunRunning || run.Background {
		return out, nil
	}
	_, err = m.s.events.Commit(ctx, run.ParentSessionID, func(tx *sqlTx) error {
		ok, err := m.runs.SetRunBackgroundTx(ctx, tx, childID, true)
		if err != nil {
			return err
		}
		if !ok {
			return errNoop
		}
		return nil
	}, NewEvent(event.SubagentBackgrounded, map[string]any{
		"child_session_id": childID, "call_id": run.ParentCallID, "turn_id": run.ParentTurnID,
		"description": run.Description, "by_client": clientID,
	}))
	if err != nil {
		if err == errNoop {
			return out, nil
		}
		return nil, err
	}
	m.mu.Lock()
	delete(m.foreground, childID)
	m.fromForeground[childID] = true
	m.mu.Unlock()
	m.signalWaiters(childID) // the parent's task call returns
	out.Moved, out.Background = true, true
	return out, nil
}

// Foreground brings a running background child to the foreground of
// every client of its parent: durable subagent.foregrounded, and
// session.tree reports `foreground: true` until the run ends or the child
// is backgrounded again. The parent's model already got its launch result
// and is still notified when the child finishes; the move changes what
// clients show (the child's live progress as the parent's activity), not
// what the model sees.
func (m *AgentsModule) Foreground(ctx context.Context, childID, clientID string) (*MoveResult, error) {
	run, err := m.runningRun(ctx, childID)
	if err != nil {
		return nil, err
	}
	out := &MoveResult{SessionID: childID, Background: run.Background, Status: run.Status}
	if run.Status != sqlite.RunRunning {
		return out, nil
	}
	m.mu.Lock()
	already := !run.Background || m.foreground[childID]
	if !already {
		m.foreground[childID] = true
	}
	m.mu.Unlock()
	if already {
		return out, nil
	}
	if err := m.s.events.Durable(ctx, run.ParentSessionID, event.SubagentForegrounded, map[string]any{
		"child_session_id": childID, "call_id": run.ParentCallID, "description": run.Description, "by_client": clientID,
	}); err != nil {
		return nil, err
	}
	out.Moved, out.Background = true, false
	return out, nil
}

// startedInForeground reports whether a running child started in the
// foreground and was moved to the background.
func (m *AgentsModule) startedInForeground(childID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fromForeground[childID]
}

// isForeground reports whether a background child was brought to the
// foreground (agent.foreground) and still runs.
func (m *AgentsModule) isForeground(childID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.foreground[childID]
}

// backgroundedResult is the task result of a foreground call whose
// child a user moved to the background: Claude Code's async_launched
// result, as for a child started in the background.
func backgroundedResult(childID, outputFile string, data map[string]any) tools.Result {
	data["background"], data["status"], data["moved_to_background"] = true, agents.StatusRunning, true
	return tools.Result{Output: AsyncLaunchText(childID, outputFile), Data: data}
}
