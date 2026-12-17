package history

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// copySubagentsForFork gives a fork its own copy of every subagent the
// source session started in the copied turns and that has finished
// (Claude Code 2.1.348, D348-32: /branch copies the session's subagent
// transcripts, so the branch can message an earlier agent by the id in
// its conversation; the agent resumes in the branch, its answer comes
// back there, and the original's transcript is left as it was). Each
// copy is a subagent session of the fork whose metadata names the agent
// it stands for (application.MetaForkedFromAgent): SendMessage to the
// original id from the fork reaches the copy. A subagent still running
// is not copied: it goes on in the original session. A copy that cannot
// be made is skipped (the message then reaches the original agent).
func (m *Module) copySubagentsForFork(ctx context.Context, srcID, forkID string, turnMap map[string]string) {
	db := m.svc.DB().SQL()
	runs, err := sqlite.AgentRepo{}.RunsByParentTx(ctx, db, srcID)
	if err != nil {
		return
	}
	for _, run := range runs {
		newTurn, ok := turnMap[run.ParentTurnID]
		if !ok || run.Status == sqlite.RunRunning {
			continue
		}
		child, err := m.svc.SessionGet(ctx, run.ChildSessionID)
		if err != nil || child.Kind != session.KindSubagent || child.Status == session.Archived {
			continue
		}
		_ = m.copySubagent(ctx, child, run, forkID, newTurn)
	}
}

// copySubagent copies one finished subagent of a forked session under
// the fork (copySubagentsForFork).
func (m *Module) copySubagent(ctx context.Context, child *session.Session, run *sqlite.SubagentRun, forkID, parentTurnID string) error {
	db := m.svc.DB().SQL()
	items, err := m.hist.VisibleTx(ctx, db, child.ID)
	if err != nil {
		return err
	}
	meta := copyMap(child.Metadata)
	// The agent the copy stands for: the first original, through forks
	// of forks.
	if meta[application.MetaForkedFromAgent] == "" {
		meta[application.MetaForkedFromAgent] = child.ID
	}
	cp, err := m.svc.SessionCreateWith(ctx, application.CreateOptions{
		Name: child.Name, WorkspacePath: child.WorkspacePath,
		Lineage: session.Lineage{
			Kind: session.KindSubagent, ParentSessionID: forkID,
			ParentTurnID: parentTurnID, ParentCallID: run.ParentCallID,
		},
		Config: copyMap(child.Config), Metadata: meta,
	})
	if err != nil {
		return err
	}
	turnMap := map[string]string{}
	var newTurns []*turn.Turn
	for _, it := range items {
		if _, ok := turnMap[it.TurnID]; ok || it.TurnID == "" {
			continue
		}
		orig, err := m.svc.TurnLookup(ctx, it.TurnID)
		if err != nil {
			continue
		}
		t := *orig
		t.ID = domain.NewTurnID()
		t.SessionID = cp.ID
		t.ExecutionID = ""
		t.Metadata = copyMap(orig.Metadata)
		t.Metadata["forked_from_turn"] = orig.ID
		turnMap[it.TurnID] = t.ID
		newTurns = append(newTurns, &t)
	}
	copied := *run
	copied.ChildSessionID = cp.ID
	copied.ParentSessionID = forkID
	copied.ParentTurnID = parentTurnID
	copied.ChildTurnID = turnMap[run.ChildTurnID]
	if copied.CompletedAt == nil {
		now := time.Now().UTC()
		copied.CompletedAt = &now
	}
	return m.svc.DB().WithTx(ctx, func(tx *sqlite.Tx) error {
		for _, t := range newTurns {
			if err := m.svc.Repos().Turns.InsertTx(ctx, tx, t); err != nil {
				return err
			}
		}
		var last int64
		for _, it := range items {
			c := it
			c.ID = domain.NewItemID()
			c.SessionID = cp.ID
			c.TurnID = turnMap[it.TurnID]
			if err := m.hist.InsertCopyTx(ctx, tx, &c); err != nil {
				return err
			}
			last = it.Seq
		}
		if err := m.hist.SetItemSequenceTx(ctx, tx, cp.ID, last); err != nil {
			return err
		}
		return sqlite.AgentRepo{}.InsertRunTx(ctx, tx, &copied)
	})
}
