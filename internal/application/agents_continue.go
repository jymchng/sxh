package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// ContinueRun keeps the run of the subagent childID open past its turn
// turnID and sends input as the child's next turn (source system, turn
// metadata meta): a blocking SubagentStop hook makes the subagent go on
// with the hook's reason as its next input (EXT-01, Claude Code parity).
// The parent learns of the result (the foreground task result or the
// task notification) only when the continued turn ends.
//
// It must be called before turnID's terminal event is committed (the
// agent loop's OnTurnEnd hooks run before it). If the input cannot be
// queued (the child was closed meanwhile) the run finishes with turnID.
func (m *AgentsModule) ContinueRun(ctx context.Context, childID, turnID, input string, meta map[string]string) error {
	run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), childID)
	if err != nil {
		return err
	}
	if run.Status != sqlite.RunRunning || (run.ChildTurnID != "" && run.ChildTurnID != turnID) {
		return fmt.Errorf("%w: subagent %s has no open run for turn %s", errInvalid, childID, turnID)
	}
	// Claude Code 2.1.353 (D353-36): a subagent that reported through
	// SubagentHandback and is kept going by the hook may report again;
	// its first report stands until it does.
	m.handbackReopen(ctx, childID)
	m.mu.Lock()
	m.continuing[childID] = turnID
	m.mu.Unlock()
	ctx = context.WithoutCancel(ctx)
	go func() {
		// Queued from a goroutine: the child is still ending turnID.
		if _, err := m.s.EnqueueInput(ctx, childID, input, SourceSystem, meta); err != nil {
			m.s.log.Warn("agents: continue a subagent after a blocking SubagentStop hook", "child", childID, "err", err)
			m.mu.Lock()
			if m.continuing[childID] == turnID {
				delete(m.continuing, childID)
			}
			m.mu.Unlock()
			m.finishRun(ctx, childID, turnID, false)
		}
	}()
	return nil
}

// followedTo is the turn that continued the ended turn turnID ("" when
// none started yet); takeFollowed also forgets the link.
func (m *AgentsModule) followedTo(turnID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.followed[turnID]
}

func (m *AgentsModule) takeFollowed(turnID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.followed[turnID]
	delete(m.followed, turnID)
	return next
}

// continuedFrom reports whether the run of childID goes on past its
// ended turn turnID (ContinueRun): the run is not finished with it.
func (m *AgentsModule) continuedFrom(childID, turnID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return turnID != "" && m.continuing[childID] == turnID
}

// waitsFrom reports whether the run of childID goes on past its ended
// turn turnID with a notice of its background work.
func (m *AgentsModule) waitsFrom(childID, turnID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return turnID != "" && m.waitNoticed[childID] == turnID
}

// handOver gives the background agents that run, started by a foreground
// subagent that has given its report, to the caller it reported to: that
// session waits for them and is told how they end (Claude Code 2.1.354,
// live, zfgagent). The caller gets a subagent.started of its own for
// each.
func (m *AgentsModule) handOver(ctx context.Context, from *sqlite.SubagentRun) {
	runs, err := m.runs.RunsByParentTx(ctx, m.s.db.SQL(), from.ChildSessionID)
	if err != nil {
		return
	}
	for _, r := range runs {
		if !r.Background || r.Status != sqlite.RunRunning {
			continue
		}
		child, err := m.s.SessionGet(ctx, r.ChildSessionID)
		if err != nil || child.Config[ConfigTeammate] != "" {
			continue
		}
		_, err = m.s.events.Commit(ctx, from.ParentSessionID, func(tx *sqlTx) error {
			ok, err := m.runs.HandOverRunTx(ctx, tx, r.ChildSessionID, from.ParentSessionID)
			if err == nil && !ok {
				return errNoop
			}
			return err
		}, NewEvent(event.SubagentStarted, map[string]any{
			"child_session_id": r.ChildSessionID, "call_id": r.ParentCallID, "turn_id": from.ParentTurnID, "child_turn_id": r.ChildTurnID,
			"description": r.Description, "subagent_type": r.SubagentType, "background": true, "model": r.Model,
			"run": r.Runs, "source": SourceSubagent, "from_session_id": from.ChildSessionID,
		}))
		if err != nil && !errors.Is(err, errNoop) {
			m.s.log.Warn("agents: hand over a background agent", "child", r.ChildSessionID, "to", from.ParentSessionID, "err", err)
		}
	}
}
